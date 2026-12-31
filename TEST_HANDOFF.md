# MS 图片 POST 与 CS 单桶联调测试交接

请在可访问本机回环 TCP 和 WSL SeaweedFS 的 Windows 会话运行。工作区含两个独立 Go 仓库，相关改动已提交。无需操作归档的 .NET 服务。请报告失败用例、实际状态码和复现条件，不输出凭据、完整签名 URL 或带 src 的查询串。

## 当前源码实机结果（2026-12-31）

Windows amd64，Go 1.27.5，ffmpeg 和 ffprobe 均为 N-131207-gda8c815cd5。使用现有外部样本，未使用 overlay。18020 未监听，18200 旧进程的 /functions 没有 POST，二进制构建修订号为 05d5a7a。保留原进程，另用本轮源码构建的 nodynamic 版本 regression-20261231 在随机回环端口测试。上线时先替换旧 MS，确认七个 POST 路由可用后再切换 CS。

- 两个仓库分别通过 gofmt -l .、go test ./... -count=1、go test -race ./... -count=1、go vet ./...、git diff --check 和 Windows/Linux amd64 构建。MS 无跳过项，视频样本测试、真实 TCP 回源和 TestFunctionsJSONMatchesGenerator 均通过。Linux 未运行实机测试。
- 本地 HTTP 源提供 PNG、JPEG、Orientation=6 的 JPEG、透明 PNG、12 帧 GIF 和 WebP。六个图片端点及 /file/type 共 42 组 GET/POST 对比通过。三种哈希是 16 位小写十六进制。JSON 仅 GET 含 src，WebP 逐字节相同。160×80 的旋转图片显示为 80×160，40×40 裁剪、透明中心像素、GIF 输出 10 帧和默认 quality=80 均验证通过。
- GET 共访问样本源 42 次，结束后 CACHE_DIR 为空。随后用普通文件占住测试缓存目录路径，POST 仍成功，包括 24 个并发缩略图请求，样本源计数未增加。结合源码确认 POST 不调用回源、临时文件或新增并发闸门。未进行系统全流量抓包。
- /file/type 的 0、1、511、512、513 字节依次为 422、200、200、200、413。小实例 MAX_SOURCE_BYTES=274 时六个图片接口均为 274 字节 200、275 字节 413。分别使用固定长度、未知长度流和显式分块，HTTP/1.1 客户端对未知长度流自动分块。另有 Go 处理器测试直接设置 ContentLength=-1。默认实例 /image/dimensions 接受恰好 64 MiB 的有效 PNG 加填充，声明或分块实传多一字节均为 413。
- 空体、非法图片为 422，混用 src、非法尺寸和质量为 400。六个视频和三个摘要接口 POST 均为 405。GET 实测视频尺寸、时长、帧率、取帧、无封面 404 及三种摘要。中英文 /functions 均为 23 项，其中 7 项 POST，验证了本地化说明、二进制输入和无 src 输出。
- 修复慢上传超时。原先 REQUEST_TIMEOUT=120ms 时停发 400ms 后补齐数据，/file/type 返回 200，图片接口直到收到余下数据才返回 504。现在七个二进制 POST 共用超时处理，通过 ResponseController 限制阻塞读取。在客户端仍未补齐请求体时，两个实机接口均已返回 504。新增 TestBinaryPostReadTimeout 通过 TCP 覆盖两条路径。
- 修复后重新构建并通过上述实测、CS TestS3Media 竞态联调和独立 CS 对 PNG、JPEG、MP4、空文件的单桶联调。默认及内外地址分离配置均通过，详见 content-service/HANDOFF.md。临时进程和配置已清理，专用桶内保留测试对象。

## 1. MS 回归

需 Go、ffmpeg、ffprobe 可用。用 PowerShell 运行，检查每条命令的退出码。

```powershell
Set-Location S:\local\repos\hm-service\content-service\media-service
go test -race ./internal/httpapi -run 'TestImagePost|TestImageGETPOSTParity|TestFileTypePost|TestFunctions' -count=1 -v
go test -race ./... -count=1
go vet ./...
git diff --check
```

`TestImageGETPOSTParity` 自建 HTTP 图片源。确认 thumbnail、average-hash、difference-hash、perceptual-hash、dimensions、exif 六项都运行通过。WebP 应字节相同，JSON 只差 GET 的 src。`TestFunctionsJSONMatchesGenerator` 应通过，提交文件需包含新增的 `internal/httpapi/image_post_test.go` 以及更新的 `functions.json`。

## 2. 新版 MS 实机

先确认运行的是新二进制。若已有实例占用端口，请改用空闲端口并同步调整测试脚本。以下示例仅在 18200 空闲时使用，假定在 Windows 启动 MS，S3 对 MS 可达的地址为 http://127.0.0.1:8333。

```powershell
go run ./cmd/media --host 127.0.0.1 --port 18200 --allowed-origins http://127.0.0.1:8333
```

另开终端，选择一张小 PNG 替换 sample.png。确认 `GET /functions` 有 6 条图片 POST 和 1 条文件类型 POST。

```powershell
$ms = 'http://127.0.0.1:18200'
(Invoke-RestMethod "$ms/functions").functions | Where-Object method -eq POST | Select-Object name,path
curl.exe -fsS -H "Content-Type: application/octet-stream" --data-binary "@sample.png" "$ms/image/dimensions"
curl.exe -fsS -H "Content-Type: application/octet-stream" --data-binary "@sample.png" "$ms/image/thumbnail?width=320&height=180&quality=80" -o "$env:TEMP\ms-test-preview.webp"
```

| 场景 | 预期 |
| --- | --- |
| 原始完整图片，缩略图参数在 Query | 200，320×180 WebP，其他接口的 JSON 无 src |
| 旋转 EXIF JPEG、动画 GIF | 方向与 GET 一致，动画缩略图与 GET 一致 |
| 图片 POST 携带 src、非法尺寸或质量 | 400 |
| 空体、非图片，缩略图参数有效 | 422 |
| 临时实例设置 `--max-source-bytes` 为小 PNG 的字节数 | 刚好等于上限成功，多 1 字节返回 413，分块传输也应检查 |
| 图片体积超过 64 MiB，即使配置更大 | 413 |
| `/file/type` 发送 512、513 字节 | 分别 200、413 |
| 视频或文件摘要 POST | 405 |
| 多个同图请求 | 独立处理，图片 POST 无并发闸门、无 singleflight |

## 3. CS + SeaweedFS

使用单个专用测试桶 temp 及其受限身份。先确认 MS 允许内部 S3 源。脚本交互读取一组密钥，测试后保留随机原件和缩略图，不清桶。

```powershell
Set-Location S:\local\repos\hm-service\content-service\content-service
go test -race ./... -count=1
go vet ./...
.\scripts\test-seaweedfs.ps1 -Bucket temp -MediaPort 18200
```

如需分离地址，给脚本传 `-Server s3.example.com -InternalServer 127.0.0.1 -MediaServer 127.0.0.1`。`S3_ENDPOINT` 签出外部下载链接，`S3_INTERNAL_ENDPOINT` 用于 CS 存储操作和 MS 回源，默认同外部地址。

检查 `TestS3Media` 通过。前缀探测注入 503 后不发布原件，随后正常 PUT 成功。原件位于 `cs-test/{sha}`，WebP 位于 `_cache/cs-test/{sha}/thumbnail/320x180@80.webp`。20 个并发冷请求应仅由 CS 合并为一次 MS 渲染。确认匿名访问拒绝、签名下载和 Range 成功、另一个无原件的授权 namespace 返回 404。
