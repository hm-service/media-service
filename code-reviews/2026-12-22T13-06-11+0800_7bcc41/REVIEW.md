# media cross-code review

## 结论

首轮审查完成，共记录 **6** 条 finding：**P2 3 条、P3 3 条**，最高严重度 **P2**。没有发现 P0/P1 项。3 条 P2 分别是 GIF 全帧解码的内存放大、视频 MIME 嗅探导致合法容器被拒、以及 GIF 背景处置颜色错误。

## 基线与范围

- **完整 commit SHA**：`7bcc41503fe340d84aa162b5a36b53aa2bb995a6`
- **分支**：`main`
- **审查开始时间**：`2026-12-22T13:06:11+08:00`
- **审查完成时间**：`2026-12-22T13:23:13+08:00`
- **审查范围**：整个 `media-service/` 子树，共 37 个非 `bin/` 文件（根层 5、`cmd/` 2、`i18n/` 4、`internal/config/` 2、`internal/fetch/` 3、`internal/httpapi/` 6、`internal/media/` 15）；包含 production、test、README、Dockerfile、go.mod/go.sum 和嵌入式 functions.json。其它仓库路径全部排除。
- **契约依据**：未发现 `DESIGN.md`；以范围中的 [media-service/README.md:9](../../README.md#L9) 及同文件其它约定为准。根 README 当时为 dirty，未作为本次范围的权威契约。

开始时 `git status --short` 为（写入本记录前）：

```text
 M README.md
 M src/HiroMuraki.ContentService/AppEnvs.cs
 M src/HiroMuraki.ContentService/ComputedPropertyHandlers/ImagePerceptualHashingPropertyHandler.cs
 M src/HiroMuraki.ContentService/Endpoints/GetThumbnailEndpoint.cs
 M src/HiroMuraki.ContentService/HiroMuraki.ContentService.csproj
 D src/HiroMuraki.ContentService/Media/IMediaClient.cs
 D src/HiroMuraki.ContentService/Media/LocalMediaClient.cs
 M src/HiroMuraki.ContentService/Media/MediaClient.cs
 M src/HiroMuraki.ContentService/Program.cs
 M src/HiroMuraki.ContentService/Services/BlobService.Types.cs
 M src/HiroMuraki.ContentService/Services/BlobService.cs
 M src/HiroMuraki.ContentService/Storage/LocalRepository.cs
 M src/HiroMuraki.Core/Result.cs
?? media-service/
?? src/HiroMuraki.ContentService/Endpoints/GetRawContentEndpoint.cs
?? src/HiroMuraki.ContentService/Media/MediaClient.Types.cs
```

即 **`media-service/` 整个目录为 untracked**，当前工作区内容就是审查对象；上列其它 modified/deleted/untracked 文件全部排除。审查开始前没有 `code-reviews/`。

历史核对：`git log --all --oneline -- media-service` 与 `git log --all --oneline -- media-service/code-reviews` 均无输出；HEAD 之前的三个提交都叫 `init`。因此没有上一轮 media review 或可比较的 media 提交差异，这是首轮。

## Findings

### [P2][F1] GIF 在应用 10 帧上限前解码全部帧，内存随帧数无界增长

- **位置**：[media-service/internal/media/thumbnail.go:94](../../internal/media/thumbnail.go#L94) 先调用 `gif.DecodeAll`，到 [media-service/internal/media/thumbnail.go:101-104](../../internal/media/thumbnail.go#L101-L104) 才把输出帧数截到 `MaxAnimationFrames`。
- **触发条件**：`CreateThumbnail` 收到文件长度不超过 64 MiB、逻辑画布像素数不超过 4096×4096、但帧数很多的动态 GIF。`DecodeAll` 在进入帧数限制之前分配并保留所有帧；限制只作用于之后复制到 `composeGIFFrames` 的帧数。
- **实际结果**：record 探针构造了 800 帧、128×128、文件仅 372,833 字节的合法 GIF。`CreateThumbnail(...,64,64,50)` 成功输出 3,302 字节，期间 `runtime.MemStats.TotalAlloc` 增加 **36,201,800 字节**（约 45,258 字节/帧）；实际上限 `MaxAnimationFrames` 是 10。文件大小上限不能约束这里的解码内存，接近 64 MiB 的输入可把放大进一步推高，存在 OOM 风险。
- **修复建议**：不要对不受帧数约束的输入直接 `gif.DecodeAll`。用逐帧 `gif.Decoder` 在读取到第 `MaxAnimationFrames` 帧后停止（同时保留正确合成所需的处置状态），或先用低开销预扫拒绝超限文件；补充“帧数远大于 10、文件很小”的内存/帧数回归测试，保证限制发生在分配全部帧之前。

### [P2][F2] 视频入口使用不完整的 MIME 嗅探，合法的 Ogg/Theora、WMV、MPEG 视频被 422 拒绝

- **位置**：[media-service/internal/media/mime.go:30-33](../../internal/media/mime.go#L30-L33) 把 `video/x-ms-wmv`、`video/mpeg`、`video/ogg` 列为视频类型；但 [media-service/internal/media/mime.go:106-108](../../internal/media/mime.go#L106-L108) 对所有以 `OggS` 开头的文件直接返回 `audio/ogg`，而 `signatures` 分支没有 Ogg Theora、ASF/WMV 或 MPEG PS/TS 的识别。`ensureVideoPath` 在 [media-service/internal/media/toolchain.go:109-110](../../internal/media/toolchain.go#L109-L110) 要求 `ClassOf(Sniff(head)) == ClassVideo`，否则直接返回 `ErrUnprocessable`，连 ffprobe 都不会启动。
- **触发条件**：用 ffmpeg 生成并通过 ffprobe 确认为视频的真实文件，经签名 URL 调用任意 `/video/*` 接口。探针覆盖 Ogg/`libtheora`、ASF/`wmv2`、MPEG-PS/`mpeg2video`、MPEG-TS/`mpeg2video`。
- **实际结果**：四个文件的 ffprobe 都报告了视频流。Ogg 的 `Sniff` 返回 `audio/ogg`（Class 3 = Audio），另外三个返回 `""`（Class 0）；四个文件的 `/video/dimensions` 都在启动 ffprobe 前返回 **422**，`detail=source media cannot be processed`。`/file/type` 对 Ogg 返回 `audio/ogg`，对 WMV/MPEG 返回 `application/octet-stream`，与 [media-service/internal/media/mime.go:32](../../internal/media/mime.go#L32) 的类型声明也不一致。
- **修复建议**：不要把粗粒度 `Sniff` 作为视频入口的唯一准入条件；对已通过 origin allowlist 的本地文件，可让 ffprobe 判定是否存在常规视频流，`Sniff` 仅做明确非视频的快速拒绝。若坚持用嗅探，至少补 Ogg 的 Theora bitstream 识别、ASF/WMV 与 MPEG PS/TS signature，并为每个新增容器加 HTTP 层 200/422 回归测试。

### [P2][F3] GIF DisposalBackground 被清为透明而非背景色，动态缩略图画面错误

- **位置**：背景画布在 [media-service/internal/media/thumbnail.go:125](../../internal/media/thumbnail.go#L125) 以全透明 NRGBA 创建；[media-service/internal/media/thumbnail.go:133-134](../../internal/media/thumbnail.go#L133-L134) 对 `gif.DisposalBackground` 调用 `clearNRGBA`，把区域清零为 RGBA(0,0,0,0)。代码从未读取 `gif.GIF.BackgroundIndex` 或全局调色板中的背景色。
- **触发条件**：GIF 全局调色板有背景色，`BackgroundIndex=1`，第 0 帧的处置方法是 `DisposalBackground`。探针的 4×4 GIF 中背景为不透明明绿色，第 0 帧只覆盖左上 2×2（红色），第 1 帧画右下 2×2。GIF 语义要求处置后清除区域恢复背景色，而不是透明。
- **实际结果**：解码服务生成的动态 WebP，第 1 帧的 (0,0) 是 `color.NRGBA{0,0,0,0}`；按源 GIF 应是不透明绿色 `{0,255,0,255}`。这会让带背景色的背景处置帧出现透明空洞/露出上一帧，与源 GIF 观感不一致。
- **修复建议**：合成开始前用全局调色板和 `BackgroundIndex` 初始化画布；`DisposalBackground` 清区域时应写入该背景色（透明背景则保持透明），不要无条件清零。补一个解码输出的像素级回归测试，覆盖背景色和透明背景两种情况。

### [P3][F4] 路由层生成的 404/405 不是 problem+json，也未带 no-store

- **位置**：[media-service/internal/httpapi/server.go:87-107](../../internal/httpapi/server.go#L87-L107) 只给已注册的 `GET` pattern 设置 handler，没有 unknown-path / method-not-allowed 的 problem 处理。[media-service/README.md:9](../../README.md#L9) 约定错误响应为 `application/problem+json`、成功/错误响应统一处理缓存与本地化。
- **触发条件**：向已知路径发 `POST /image/thumbnail`，或 `GET /does-not-exist`。
- **实际结果**：前者返回 405、`Content-Type: text/plain; charset=utf-8`、无 `Cache-Control`，body 为 `Method Not Allowed\n`；后者返回 404、同样的 text/plain，body 为 `404 page not found\n`。响应没有 problem 的 `type/title/status/detail`，也不会按 problem 的文案本地化；`Content-Language` 仍由外层设置成 en-us。
- **修复建议**：为 ServeMux 的未匹配路径和 405 统一走 `writeProblem`（自定义 catch-all/方法分派，或包一层能接管默认响应并重写 problem 的 handler），并测试 `Content-Type`、`Cache-Control: no-store`、中文标题和字段完整性。

### [P3][F5] Accept-Language 忽略 q=0 与通配范围的特异度，错选用户明确拒绝的语言

- **位置**：[media-service/i18n/i18n.go:103-118](../../i18n/i18n.go#L103-L118) 只保留“当前最高 q 的匹配”；`splitQuality` 对 q=0 返回空 tag 后整条被跳过，没有任何“某个语言被显式拒绝”的状态；通配符 `*` 在 [media-service/i18n/i18n.go:111-114](../../i18n/i18n.go#L111-L114) 被直接当作默认语言 English。
- **触发条件**：请求头 `Accept-Language: en;q=0,zh;q=0.1,*;q=1`。按 HTTP 内容协商，`en` 被更具体的范围显式拒绝，`zh` 的最具体范围是 q=0.1，通配符不覆盖已显式列出的范围，服务支持的语言里应选 `zh-cn`。服务实际返回 `en-us`。另一个更直接的探针 `en;q=0,*;q=0.5` 也返回 `en-us`，但 English 已被显式拒绝，`zh-cn` 才是可接受项。
- **实际结果**：`i18n.Negotiate("en;q=0,zh;q=0.1,*;q=1") == "en-us"`，`i18n.Negotiate("en;q=0,*;q=0.5") == "en-us"`；错误文案、`Content-Language` 和函数目录都会用错语言。
- **修复建议**：对每个支持的语言分别找“最具体的匹配范围”（精确 > 前缀 > 通配），记录 q=0 的排除，再在这些有效 q 中取最高；无法满足时按契约回退。补 `q=0`、显式范围与通配组合、大小写和多个 q 参数的测试。

### [P3][F6] “严格” base64url 仍接受 CR/LF，未真正限定字符集

- **位置**：[media-service/internal/httpapi/server.go:472](../../internal/httpapi/server.go#L472) 只调用 `base64.RawURLEncoding.Strict().DecodeString(encoded)`。`RawURLEncoding` 确实会拒绝 `=` padding（已有测试通过），但 Go 的 base64 decoder 会忽略 `\r` 和 `\n`，`Strict()` 并不改变这一点。
- **触发条件**：在合法的 unpadded base64url `src` 中间插入 `%0A`（例如取标准编码前 4 个字符后插入 LF）。`url.ParseQuery` 把它解码为真实 LF，随后 `DecodeString` 跳过该字符。探针对 `/file/sha256` 分别发送 canonical 和带 `%0A` 的 `src`。
- **实际结果**：带 LF 的请求没有被拒绝为 400，而是 **200**，返回与 canonical 完全相同的 `src` 和摘要。按 [media-service/README.md:7](../../README.md#L7) 的“无 padding 的 base64url 编码”契约，这个非字母字符不应被接受；目前错误文案和测试只覆盖了 padding，没有覆盖换行。
- **修复建议**：解码前验证字符串仅由 `[A-Za-z0-9_-]` 构成（并保留 RawURLEncoding.Strict 的尾位校验），或在调用 decoder 前显式拒绝 `\r`/`\n`；为带 padding、CR、LF 和其它非法字符补表驱动测试。

## 重点核对项

- **`ALLOWED_ORIGINS` / `--allowed-origins` 改名**：在 `media-service/` 全文检索 `ALLOWED_*`、`allowed-*` 配置名，README、i18n、[media-service/internal/config/config.go:40](../../internal/config/config.go#L40) 与测试中均为新名，没有发现旧配置名残留；CLI 与 env 的对应关系及 CLI 覆盖测试通过。
- **`CACHE_DIR` / `--cache-dir`**：默认值是系统临时目录；[media-service/internal/config/config.go:43](../../internal/config/config.go#L43) 读取 env，[media-service/internal/fetch/fetch.go:59-61](../../internal/fetch/fetch.go#L59-L61) 创建目录，[media-service/internal/fetch/fetch.go:191](../../internal/fetch/fetch.go#L191) 用 `os.CreateTemp(f.cacheDir, ...)` 创建源临时文件。其余 7 个环境变量也都有同名语义的 CLI flag；优先级/无效 env 覆盖测试通过。未发现该项的问题。
- **`/video/frames/{x}` 子进程闸门**：`VideoFrame` 在 [media-service/internal/media/video.go:238-244](../../internal/media/video.go#L238-L244) acquire 并 defer release，随后才调用 [media-service/internal/media/video.go:248](../../internal/media/video.go#L248) 的 ffprobe 和 [media-service/internal/media/video.go:255](../../internal/media/video.go#L255) 的 ffmpeg；闸门确实覆盖 ffprobe→ffmpeg 两段。`TestVideoFrameHoldsSubprocessSlotDuringFFmpeg` 通过，helper 的文件握手证明 ffmpeg 启动时槽位仍被持有。**测试局限**：断言只发生在 helper 写出 `ffmpeg.started` 之后，没有在 ffprobe 阶段单独探测槽位；ffprobe 覆盖目前来自代码读取，不是该测试直接证明的。另测试通过直接向内部 channel 发送探测槽位，和实现结构有耦合。
- **直通道 alpha 修复**：`renderFrame` 已使用 `image.NRGBA`（[media-service/internal/media/thumbnail.go:85-86](../../internal/media/thumbnail.go#L85-L86)），WebP 编码器会将该类型按直通道 RGB 导入。内置 [media-service/internal/media/thumbnail_test.go:35](../../internal/media/thumbnail_test.go#L35) 测试通过。该测试输入输出均为 32×32，没有发生真实尺寸变化；我额外跑了 32×32→16×16 的同色半透明 NRGBA 探针，中心解码为 `{R:189 G:119 B:49 A:128}`（源 200/120/40/128，落在原测试 ±12 的有损容差内），确认缩小路径没有重新变暗。

## 实际 build/test 与探针

环境：Windows PowerShell 7.7.1；`go version go1.27.5 windows/amd64`；PATH 中 ffmpeg/ffprobe 为 `N-129944-ge061d2c014-20261213`；`data_test/image` 与 `data_test/video` 夹具存在。工作目录 `S:\local\repos\content-service\media-service`。

| 命令 | 实际结果 |
| --- | --- |
| `go build ./...` | exit 0 |
| `go vet ./...` | exit 0 |
| `go mod verify` | `all modules verified`，exit 0 |
| `go run ./cmd/functionsgen -check` | exit 0 |
| `go test ./... -count=1 -v` | exit 0；i18n/config/fetch/httpapi/internal/media 全部 PASS；内部 media 28.118s，httpapi 3.076s |
| `go test ./... -count=1 -json`（独立复跑并统计） | exit 0；85 个顶层 Test 的 pass 事件，0 fail，0 skip；`cmd/media`、`cmd/functionsgen` 无 test files |

复现脚本保存在 [media-service/code-reviews/2026-12-22T13-06-11+0800_7bcc41/scripts/main.go](scripts/main.go)（同名 `go.mod`/`go.sum` 为脚本模块）。执行：

```powershell
Set-Location 'S:\local\repos\content-service\media-service\code-reviews\2026-12-22T13-06-11+0800_7bcc41\scripts'
go run .
```

退出码 0。主要输出：容器探针四个文件 ffprobe 均为视频而 `/video/dimensions` 均 422；405/404 是 text/plain；带 LF 的 src 返回 200；800 帧 GIF 的 TotalAlloc 增量 36,201,800 字节；DisposalBackground 后像素为透明；32→16 alpha 缩小中心 `{189,119,49,128}`；语言探针均为 `en-us`。脚本只写系统 TEMP，不写审查对象。

## 待确认与未验证项

- **待确认（未计入 finding）**：[media-service/cmd/media/main.go:41-48](../../cmd/media/main.go#L41-L48) 的 `http.Server` 没有 `WriteTimeout`，handler 在 [media-service/internal/httpapi/server.go:274](../../internal/httpapi/server.go#L274) 等位置的 `w.Write` 也不感知 RequestTimeout context；若响应足够大且客户端停止读取，理论上 context 过期后仍可能阻塞在 socket write，并拖住 defer 的临时文件删除。本次用 0.46 MB、8.2 MB、67.1 MB 的本地慢读探针均未复现阻塞（Windows 回环接受了整个响应，handler 在超时后已退出），因此未作为 finding；请确认是否由反向代理的写超时兜底，或在代码内设置写截止时间。
- 未运行 `go test -race`。
- 未构建或运行 Docker 镜像（Dockerfile 仅做静态阅读），未验证容器内 ffmpeg 版本与默认目录权限。
- 未做真实外网源、持续高并发或长期稳定性/内存压测；本次探针使用本地 httptest 源和本地生成的媒体文件。
- 没有历史 media commit 或旧 review 可比对，因此“上一轮修复是否保持”不适用；本次只核对了 lead 列出的近期改动和当前工作区。
