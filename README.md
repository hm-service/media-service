# Media 纯函数

无状态、只读的媒体计算服务。接收源文件 URL、完整图片或用于类型探测的原始文件前缀，返回图片或视频的元数据与产物、文件类型或摘要；下载的源文件只暂存在 `CACHE_DIR` 指定的目录，请求结束后删除。不读写数据库、对象存储或业务缓存。

## 通用约定

- 通过 GET 调用媒体计算接口时必须提供查询参数 `src`。`src` 是完整源 URL 的 UTF-8 base64url 编码，必须无 `=` padding，解码后不超过 8192 字节。
- 源只允许 `ALLOWED_ORIGINS` 列出的 `http`/`https` 来源；重定向逐跳校验，最多 5 跳。源类型由字节嗅探判断，不信任上游 `Content-Type`。
- 成功响应为媒体字节或 JSON，统一带 `Cache-Control: no-store`；错误为 `application/problem+json`。用户文案默认 `en-us`，按 `Accept-Language` 在 `en-us` / `zh-cn` 间协商；响应带 `Content-Language` 与 `Vary: Accept-Language`。
- 图片文件不超过 64 MiB；图片解码与视频取帧的显示像素不超过 4096×4096。源响应默认不超过 256 MiB，单请求时限默认 2 分钟。
- 所有响应带 `X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`X-Frame-Options: DENY`。

## `/image`

六个图片接口都允许 POST 完整图片的原始二进制数据，建议使用 `application/octet-stream`。缩略图参数仍在查询串中。POST 不回源、不写临时文件，JSON 结果省略 `src`。每个请求独立处理，并发控制由调用方负责。

- 请求体上限为 `min(MAX_SOURCE_BYTES, 64 MiB)`。声明超限或流式超限均返回 413。
- 携带 `src` 或参数非法返回 400，空体或无法识别的图片返回 422。
- `POST /file/type` 仍只接收前 1–512 字节。视频和文件摘要接口仍只支持 GET。

```powershell
curl.exe --data-binary "@sample.png" -H "Content-Type: application/octet-stream" "http://127.0.0.1:8080/image/thumbnail?width=320&height=180&quality=80" -o preview.webp
```

| 路由 | 作用与关键特性 |
| --- | --- |
| `GET 或 POST /image/thumbnail` | 按目标宽高比裁剪并缩放到恰好 `width×height` 的 WebP；支持 JPEG、PNG、GIF、WebP、BMP、TIFF，EXIF 方向先摆正；多帧 GIF 最多取 10 帧并输出动态 WebP。`width`、`height` 必填（1–2048），`quality` 默认 80（1–100）。 |
| `GET 或 POST /image/average-hash` | 64 位均值哈希（aHash），JSON 输出 `averageHash`。 |
| `GET 或 POST /image/perceptual-hash` | 64 位感知哈希（pHash），JSON 输出 `perceptualHash`。 |
| `GET 或 POST /image/difference-hash` | 64 位差值哈希（dHash），JSON 输出 `differenceHash`。 |
| `GET 或 POST /image/dimensions` | 按 EXIF Orientation 摆正后的像素尺寸；只读文件头，不受像素数上限约束。 |
| `GET 或 POST /image/exif` | EXIF 标签字典；无 EXIF 的合法图片返回空的 `exif` 字典。 |

三种哈希先将图片按 EXIF 摆正并转为 8 位灰度（忽略 alpha，动图只取首帧），输出 16 位小写十六进制。图片文件上限 64 MiB；哈希与解码缩略图另受 4096×4096 像素上限约束。

## `/video`

| 路由 | 作用与关键特性 |
| --- | --- |
| `GET /video/thumbnail` | 在视频总时长的 20% 处取一帧，按 `/image/thumbnail` 的规则裁剪、缩放为 WebP；同一组 `width`、`height`、`quality` 参数。 |
| `GET /video/dimensions` | 第一路常规视频流的显示尺寸，已计入像素长宽比和旋转。 |
| `GET /video/duration` | 视频时长（秒），优先取容器时长。 |
| `GET /video/framerate` | 平均帧率，取 `avg_frame_rate`。 |
| `GET /video/frames/{x}` | 在时间点 `x` 取帧，按显示尺寸返回无损 PNG；`x` 由 `h`、`m`、`s`、`ms` 按此顺序组成（如 `1.5s`），范围 `[0, duration)`。 |
| `GET /video/poster` | 返回视频附加封面（`attached_pic` 或 `cover.*` 图片附件）的原始字节；无附加封面返回 `404`。 |

元数据接口只读取第一路常规视频流（不含附加封面），不应用像素数上限。取帧要求显示像素不超过 4096×4096。视频处理调用 ffprobe/ffmpeg，子进程并发受进程内闸门限制，名额为 `max(1, GOMAXPROCS(0)-2)`。

## `/file`

| 路由 | 作用与关键特性 |
| --- | --- |
| `GET /file/type` | 用源字节前 512 字节嗅探 `contentType`；嗅探失败时可用可选 `fileName` 按扩展名兜底，否则为 `application/octet-stream`。不读 URL 路径扩展名或上游 `Content-Type`。 |
| `POST /file/type` | 请求体为文件开头 1–512 字节原始数据，建议使用 `application/octet-stream`。可选查询参数 `fileName` 与 GET 同义。只返回 `{"contentType":"image/png"}` 形式的 JSON，不含 src。 |
| `GET /file/sha256` | 整个源文件的 SHA-256，JSON 输出小写十六进制字段 `sha256`。 |
| `GET /file/sha512` | 整个源文件的 SHA-512，JSON 输出小写十六进制字段 `sha512`。 |
| `GET /file/md5` | 整个源文件的 MD5，JSON 输出小写十六进制字段 `md5`；仅用于兼容校验。 |

`/file/type` 的 GET 请求只读取前缀，不受 `MAX_SOURCE_BYTES` 约束；摘要接口读取完整源文件并受该上限约束。

POST 直接探测请求体，不发起下载，不使用 multipart、base64 或请求头中的类型。空体返回 422，带 src 返回 400。超过 512 字节返回 413，包括未提供 Content-Length 的流式请求。调用方应自行截取文件前缀。

二进制 POST 的请求体读取受 `REQUEST_TIMEOUT` 和 HTTP 服务的 30 秒读取时限约束，取较早的截止时间。超时返回 504。图片计算还会在返回结果前检查请求上下文。

## `/functions`

`GET /functions` 返回随二进制嵌入的函数目录，包含函数名、路径、输入、输出及按 `Accept-Language` 本地化的说明。无需 `/api` 前缀。

## `/livez`、`/readyz`

`GET /livez` 只要进程运行就返回 200 和空响应体，且不写访问日志。`GET /readyz` 在 `CACHE_DIR` 中创建、写入、
读回并删除探针文件成功时返回 200 和空响应体，否则返回 503 problem+json；详细错误只写日志。

## 日志

日志为 JSON，输出到 stdout，每条记录带 `timestamp`（RFC 3339）与 `service`。访问日志一行请求一条，含
`client_ip`、`method`、`path`、`status`、`duration_ms`；`/livez` 不记录。启动与停止日志为 `server started`、
`shutdown signal received`、`server shutdown`；`server started` 带构建注入的 `version` 字段（默认 `dev`）。
优雅关闭等待 5 秒，超时以退出码 254 结束。

## 测试

```powershell
go test -tags nodynamic -count=1 -v ./...
go test -tags nodynamic ./internal/media -run '^$' -bench 'GIFThumbnail|PerceptualBlock' -benchmem
```

外部样本位于本目录的 `.data-test-media/`，视频集成测试使用 PATH 中的 ffmpeg 和 ffprobe。缺少样本或工具时，请查看测试输出中的 `SKIP`。方向变换、透明像素、GIF 恢复策略与 WebP 颜色范围另有内存构造的测试。

Go 参考集对非 JPEG 图像逐位比较哈希。JPEG 解码舍入可造成 1 位差异，07 组仍要求完全相同。独立 HTTP 校验器对所有哈希均逐位比较，运行方式见 `.data-test-media/validator/README.md`。

## 构建

```powershell
.\scripts\build.ps1
```

生成 `dist/media-<platform>-<arch>` 四个目标（Windows 产物带 `.exe`），固定 `CGO_ENABLED=0`、`-trimpath` 与
`-ldflags "-s -w"`，并通过 `-X main.version` 注入版本；`-Version` 默认 `dev`。构建使用 `-tags nodynamic`，
关闭 `gen2brain/webp` 的动态库加载，否则 Linux 产物会依赖系统的 libwebp/libc，无法静态链接。

## 运行与配置

```powershell
go run ./cmd/media --allowed-origins content.example.com,10.8.0.0/24 --port 8080
```

| 环境变量 | CLI 参数 | 默认值 |
| --- | --- | --- |
| `ALLOWED_ORIGINS` | `--allowed-origins` | 无（必填） |
| `HOST` | `--host` | 空（所有地址） |
| `PORT` | `--port` | `8080` |
| `CACHE_DIR` | `--cache-dir` | 系统临时目录 |
| `MAX_SOURCE_BYTES` | `--max-source-bytes` | `268435456`（256 MiB） |
| `REQUEST_TIMEOUT` | `--request-timeout` | `2m` |
| `TRUSTED_PROXIES` | `--trusted-proxies` | `127.0.0.1/32,::1/128` |
| `FFMPEG_PATH` | `--ffmpeg-path` | `ffmpeg` |
| `FFPROBE_PATH` | `--ffprobe-path` | `ffprobe` |

每个环境变量都有对应的 CLI 参数，CLI 参数优先；完整参数见 `--help`。`CACHE_DIR` 目录不存在时会创建，源文件在请求结束后删除。
`HOST` 非空时必须是合法 IP 字面量，`PORT` 必须是 1–65535 的整数，否则在启动前拒绝。

`ALLOWED_ORIGINS` 逗号分隔，每项可以是：

- 完整 origin，如 `https://content.example.com:8443`：精确匹配 scheme、host、port。
- 域名，如 `content.example.com`：只按 host 匹配；`*.example.com` 匹配其任意深度的子域名。
- IP 或 CIDR，如 `10.8.0.7`、`10.8.0.0/24`：只按 host 中的 IP 字面量匹配，不会对域名做 DNS 解析。

域名、IP、CIDR 规则不检查 scheme 和 port。完整 origin 仍保持原有精确语义。

`TRUSTED_PROXIES` 只影响访问日志中 `client_ip` 的解析：直连对端必须属于可信代理，才会读取
`X-Forwarded-For`（从右向左跳过可信代理，第一个不可信地址即客户端）、回落到 `X-Real-IP`，否则使用直连地址。
该设置不改变 `ALLOWED_ORIGINS` 的回源白名单。
