# media cross-code review — response

- 对应审查：[REVIEW.md](REVIEW.md)
- 回应时间：2026-12-22T13:37:23+08:00
- 结论：F1–F6 全部修复；无未修复 finding。

## 逐项回应

### [P2][F1] GIF 在帧数上限前全帧解码 — 已修复

新增 [`gifFrameLimit`](../../internal/media/thumbnail.go#L135-L215)，先只按 GIF 块结构扫描到第 10 帧并返回该帧结束位置；[`createAnimatedGIFThumbnail`](../../internal/media/thumbnail.go#L95-L129) 只把这段前缀补上 GIF trailer 后交给 `gif.DecodeAll`，不再让它读入并保留全部帧。未解码的像素数据不会被分配。

回归测试：[`TestAnimatedGIFDecodeStopsAtFrameLimit`](../../internal/media/thumbnail_test.go#L81-L105) 验证扫描在第 10 帧后停止、完整扫描长度大于前缀长度，并验证输出仍为 10 帧。重跑 reviewer 探针：800 帧 128×128 输入的 `TotalAlloc` 增量从 **36,201,800** 降到 **5,874,096** 字节，输出仍为 3302 字节。

### [P2][F2] 合法 Ogg/Theora、WMV、MPEG 被 422 拒绝 — 已修复

按 finding 的第二个修复分支补全 sniff：[`mime.go`](../../internal/media/mime.go#L104-L125) 现在识别 Ogg Theora identification header（`\x80theora`）、ASF Header GUID、MPEG program stream 的 `00 00 01 BA/B3` 起始码、MPEG transport stream 的 188 字节同步位置，并新增 `video/mp2t` 类型。`/file/type` 对这四个实例也返回对应的视频 MIME。

回归测试：[`TestSniffVideoContainers`](../../internal/media/mime_test.go#L53-L84) 覆盖四个容器及 Ogg 音频反例；[`TestVideoMetadataAcceptsRecognizedContainers`](../../internal/httpapi/functions_handlers_test.go#L331-L381) 用 ffmpeg 生成的四个真实容器走 HTTP `/video/dimensions`，均返回 200 并校验 32×24 尺寸。未把未识别的未知格式统一放给 ffprobe，避免把 ffprobe 可读的静态图像混入视频入口；视频入口仍用明确的 sniff 类型作为准入。

### [P2][F3] GIF DisposalBackground 清为透明 — 已修复

[`gifBackground`](../../internal/media/thumbnail.go#L256-L262) 从全局调色板和 `BackgroundIndex` 取背景色；[`composeGIFFrames`](../../internal/media/thumbnail.go#L217-L254) 先用该颜色填充逻辑画布，`DisposalBackground` 时也用该颜色回填上一帧区域。无法取得有效背景色时保持透明。

回归测试：[`TestGIFBackgroundDisposalUsesPaletteColor`](../../internal/media/thumbnail_test.go#L127-L158) 检查第 0 帧未覆盖区域及处置后的第 1 帧像素都恢复为背景绿。重跑 reviewer 探针，WebP 第 1 帧 `(0,0)` 为 `{R:0 G:255 B:0 A:255}`。

### [P3][F4] 404/405 不是 problem+json — 已修复

新增 [`serveMux`](../../internal/httpapi/server.go#L177-L211)：匹配到路由仍走 `ServeMux.ServeHTTP` 以保留 path values；未匹配时先用 `responseBuffer` 捕获 ServeMux 的默认响应，404/405 分别转成 `writeProblem` 输出，405 同时保留 `Allow`；路径清理重定向继续原样转发。补充了 405 标题及路由错误文案的中英文 i18n，见 [`en-us.lang`](../../i18n/en-us.lang#L5-L20) 与 [`zh-cn.lang`](../../i18n/zh-cn.lang#L5-L20)。

回归测试：[`TestRoutingErrorsUseProblemJSON`](../../internal/httpapi/server_test.go#L857-L888) 检查 `Content-Type`、`Cache-Control: no-store`、中文标题、`detail`、`Content-Language` 及 405 的 `Allow`。重跑探针确认两条响应均为 `application/problem+json; charset=utf-8`。

### [P3][F5] Accept-Language 忽略 q=0 与通配范围特异度 — 已修复

重写 [`Negotiate`](../../i18n/i18n.go#L104-L144)：先为每个支持的语言选取最具体的匹配范围（精确 > 主语言 > 变体 > 通配），显式 q=0 会覆盖更高 q 的通配；再按质量、特异度、出现顺序选择语言，仍以 English 兜底。`splitQuality` 现在把 q=0 当作有效排除值，并拒绝超出 0..1 的 q。

在 [`TestNegotiate`](../../i18n/i18n_test.go#L9-L38) 增加 q=0 + 通配、显式拒绝覆盖通配、全称/精确范围及平局的用例。重跑原探针：`en;q=0,zh;q=0.1,*;q=1` 和 `en;q=0,*;q=0.5` 都返回 `zh-cn`。

### [P3][F6] 严格 base64url 仍接受 CR/LF — 已修复

[`decodeSource`](../../internal/httpapi/server.go#L526-L545) 在解码前逐字节验证 `[A-Za-z0-9_-]`；发现其它字符（包括 CR、LF、空格、padding、`+`）直接返回 400 `error.request.src_encoding`，随后仍保留 `RawURLEncoding.Strict()` 的尾位校验。

回归测试：[`TestDecodeSourceRejectsNonBase64URLCharacters`](../../internal/httpapi/server_test.go#L890-L907) 覆盖 LF、CR、空格、padding 与 `+`。重跑 reviewer 探针：带 `%0A` 的 `src` 从 200 变为 400。

## 验证

以下命令均在 `media-service/` 下执行并成功：

```powershell
gofmt -l .
go build ./...
go vet ./...
go mod verify
go run ./cmd/functionsgen -check
go test ./... -count=1
golangci-lint run ./...
```

- `go test ./... -count=1 -json`：**91 个顶层测试通过，0 fail，0 skip**（修复前 85，新增 6 个顶层回归测试；i18n 的 q 值用例加在现有 `TestNegotiate` 中）。
- `go test -race ./i18n ./internal/httpapi ./internal/media -run 'TestNegotiate|TestRoutingErrorsUseProblemJSON|TestDecodeSourceRejects|TestVideoMetadataAcceptsRecognizedContainers|TestAnimatedGIFDecodeStopsAtFrameLimit|TestGIFBackgroundDisposalUsesPaletteColor|TestSniffVideoContainers' -count=1` 通过。
- 重跑 reviewer 的 `scripts` 探针：四个视频容器 `/video/dimensions` 均为 200，404/405 均为 problem JSON，带 LF 的 src 为 400，GIF 800 帧解码分配降低，GIF 背景色正确，Accept-Language 两个探针均为 `zh-cn`。
- 已重建 `media-service/bin/media.exe`（此文件被 `.gitignore` 忽略）。

未验证：全量 `go test -race ./...`、Docker 镜像构建和真实外网/长期压测。REVIEW 中未计为 finding 的 `WriteTimeout` 待确认项未修改，本轮不把它当作 finding 处理。