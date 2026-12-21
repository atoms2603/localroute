# Local Account Router

Local OpenAI-compatible router tối giản cho `POST /v1/responses` và `POST /v1/images/generations`.

Yêu cầu Go 1.22 trở lên.

Router chỉ bind vào `127.0.0.1`. Nó giữ nguyên request body, thay `Authorization` bằng token của account đang hoạt động và stream response về client.

## Build

```powershell
go build -trimpath -ldflags="-s -w" -o .\bin\account-router.exe .\cmd\router
```

## Cấu hình

```powershell
Copy-Item .\config.example.json .\router.json
```

`router.json` chỉ chứa tên biến môi trường. Không ghi access token vào file.

File mẫu đã trỏ tới Codex backend `https://chatgpt.com/backend-api` với đường dẫn `/codex/responses`.

```powershell
$env:CODEX_ACCOUNT_A_TOKEN = "account-a-token"
$env:CODEX_ACCOUNT_B_TOKEN = "account-b-token"
$env:CODEX_ACCOUNT_C_TOKEN = "account-c-token"
```

## Chạy

```powershell
.\bin\account-router.exe check-config --config .\router.json
.\bin\account-router.exe start --config .\router.json
```

Router mặc định chạy tại `http://127.0.0.1:8787`.

### Chạy kiểu `localroute`

Cài package lên npm registry lần đầu bằng tài khoản npm của bạn:

```powershell
npm login
npm publish --access public
```

Sau khi publish, cài từ npm registry:

```powershell
npm install -g localroute
```

Sau đó chạy ở bất kỳ CMD hoặc PowerShell nào:

```text
localroute
```

Trong lúc package chưa publish, có thể cài trực tiếp từ workspace bằng `npm install -g .`.

Build binary và cài lệnh vào PATH người dùng:

```powershell
go build -trimpath -ldflags="-s -w" -o .\bin\account-router.exe .\cmd\router
powershell -ExecutionPolicy Bypass -File .\install.ps1
```

Mở một cửa sổ CMD hoặc PowerShell mới, sau đó chỉ cần chạy:

```text
localroute
```

Lệnh không có tham số sẽ tự tìm config tại `%APPDATA%\localroute\router.json`, tạo config mẫu nếu chưa có, khởi động server và mở dashboard mặc định. Dùng `localroute --no-open` nếu muốn chạy server mà không mở trình duyệt. Có thể tắt việc tự mở browser bằng biến môi trường `LOCALROUTE_NO_BROWSER=1`.

Khi khởi động, CMD hiển thị banner LocalRoute, dashboard URL, API base và đường dẫn config. Dừng server bằng `Ctrl+C`.

Router không yêu cầu token riêng từ Codex. Bảo vệ local dựa trên loopback binding. Không bind server ra LAN nếu chưa thêm cơ chế xác thực.

## Dashboard

Mở `http://127.0.0.1:8787/` sau khi router khởi động. Dashboard có các khu vực Endpoint, Providers, Quota monitoring và Proxy logs.

- `Providers` hiện hiển thị provider OpenAI Codex và các account trong config.
- `Add account` bắt đầu OAuth PKCE riêng của localroute và mở trang đăng nhập chính thức của OpenAI trong tab mới.
- Account bị `401` sẽ có nút `Re-authenticate` trong Providers. Nút này mở OAuth cho đúng account, thay token mã hóa và bật lại account trong selector.
- Providers hỗ trợ kéo thả account để đổi thứ tự ưu tiên. Nút `Force use` chuyển account đang hoạt động ngay lập tức. Thứ tự được lưu trong account store mã hóa.
- OAuth callback chạy tại `http://localhost:1455/auth/callback`.
- OAuth client ID được đọc từ metadata `oauth_provenance` trong file Codex local, không ghi cứng vào source.
- Token được lưu trong `%APPDATA%\localroute\accounts.dat` bằng Windows DPAPI. File này không chứa token dạng plaintext.
- `Quota monitoring` gọi endpoint usage chính thức của Codex tại `https://chatgpt.com/backend-api/wham/usage` cho từng account. Dashboard hiển thị phần trăm quota còn lại và thời điểm reset của cửa sổ 5h và 7d. Nếu một account trả lỗi, chỉ card của account đó hiển thị lỗi và selector không bị thay đổi.
- `Proxy logs` giữ tối đa 50 log gần nhất trong bộ nhớ của process. Khi đang mở trang logs, dashboard kiểm tra mỗi 500ms và chỉ render lại khi có dữ liệu mới. Log hiển thị trạng thái `streaming` ngay khi request bắt đầu. `Latency` được chốt ở server từ lúc nhận request tới khi upstream/model kết thúc.
- `POST /v1/images/generations` được chuyển tiếp nguyên body tới `upstream.images_path`, mặc định là `/codex/images/generations`.
- Codex built-in ImageGen dùng `POST /v1/responses` với tool `image_generation`. Localroute giữ nguyên tool và body Responses, nên luồng này dùng cùng selector account như request Codex thông thường.

Sau khi đăng nhập, tab callback hiển thị `Authentication Successful` và account được thêm ngay vào selector. Callback được tạo bởi một phiên Codex khác sẽ không được localroute nhận vì thiếu state và PKCE verifier tương ứng. Hãy bắt đầu lại bằng nút `Add account` trong dashboard.

## Smoke test

```powershell
curl.exe -N http://127.0.0.1:8787/v1/responses `
  -H "Content-Type: application/json" `
  --data-binary "{\"model\":\"gpt-5-codex\",\"input\":\"ping\",\"stream\":true}"
```

## Selector behavior

- Request thành công tiếp tục dùng account hiện tại.
- `401` loại account trong bộ nhớ tới khi restart hoặc re-authenticate account đó.
- `403` và mọi `429` chuyển sang account kế tiếp trong cycle hiện tại.
- Khi đã đi qua toàn bộ account, cycle mới bắt đầu từ account A.
- Lỗi mạng và `5xx` không làm thay đổi selector.
- Sau khi stream bắt đầu, router không retry hoặc đổi account.

## Test

```powershell
go test ./...
```

## Lệnh thường dùng

```powershell
go run .\cmd\router version
go run .\cmd\router check-config --config .\router.json
go run .\cmd\router start --config .\router.json
```

Binary sau khi build nằm ở `bin\account-router.exe`.
