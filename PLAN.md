# Plan Local Account Router

## Mục tiêu

Xây một router local tối giản cho Codex. Router nhận `POST /v1/responses`, chọn account theo vòng tuần tự, gắn access token, chuyển nguyên request tới Codex backend và stream response về client.

## Trong phạm vi

- Một endpoint `POST /v1/responses`.
- Streaming HTTP response.
- Danh sách account tham chiếu token qua biến môi trường hoặc credential store.
- Selector giữ account hiện tại cho tới khi account đó gặp lỗi cần failover.
- Chu kỳ A → B → C → A, không quay lại account đã hồi quota giữa chu kỳ.
- Nhận diện lỗi quota và lỗi xác thực theo chính sách rõ ràng.
- Retry từ đầu khi chưa gửi dữ liệu về client.
- Bind mặc định vào `127.0.0.1`.
- Không compression, prompt injection, memory, cache, model mapping hoặc biến đổi payload.

## Đề xuất kỹ thuật

- Ngôn ngữ: Go.
- HTTP: thư viện chuẩn `net/http`.
- Cấu hình: JSON.
- Build: một binary độc lập.
- Upstream: OpenAI-compatible URL do cấu hình cung cấp, với endpoint `/v1/responses`.
- Request body: giữ nguyên bytes để hỗ trợ retry hữu hạn.
- Response body: copy trực tiếp theo stream, không parse nội dung thành model response.

## Mô hình selector

Selector lưu `current_account`, `cycle` và danh sách account bị block trong cycle hiện tại.

- Request thành công giữ nguyên account hiện tại.
- Lỗi quota block account hiện tại trong cycle hiện tại và chuyển con trỏ sang account kế tiếp.
- Khi tất cả account đã đi qua trong cycle, tăng cycle, xóa block của cycle cũ và bắt đầu lại tại account đầu tiên.
- Account đang stream không bị thay giữa chừng.
- `401` loại account tới khi router restart hoặc reload cấu hình.
- Mọi response `429` đều chuyển sang account kế tiếp và block account hiện tại trong cycle.

## Quyết định chính

- Go được dùng để tạo binary nhỏ, có streaming và ít dependency runtime.
- Upstream là OpenAI-compatible URL trong config, không gắn cứng vào endpoint nội bộ của Codex.
- Router chỉ hỗ trợ `POST /v1/responses` trong MVP.
- Router không yêu cầu token local. Server chỉ bind vào `127.0.0.1` trong MVP.
- Access token account chỉ được đọc từ biến môi trường hoặc credential store, không ghi trực tiếp trong config.
- Account hiện tại được giữ nguyên sau request thành công.
- Mọi `429` chuyển account và block account trong cycle hiện tại.
- `401` loại account tới khi restart hoặc reload cấu hình.
- Lỗi mạng và `5xx` không làm thay đổi selector state.
- Chỉ retry khi upstream chưa phát dữ liệu response về client.

## Kế hoạch triển khai

1. Tạo Go module và CLI với các lệnh `start`, `check-config` và `version`.
2. Implement config loader, validation và token lookup từ environment.
3. Implement selector state machine với mutex và test chu kỳ A → B → C → A.
4. Implement HTTP handler cho `POST /v1/responses`, local auth và raw body buffering.
5. Implement upstream proxy, thay Authorization header, giữ các header hợp lệ và stream response.
6. Implement retry hữu hạn cho `401`, `403` theo policy và mọi `429` trước khi response bắt đầu.
7. Thêm log an toàn, không ghi token hoặc request body.
8. Viết test bằng `httptest.Server` cho failover, streaming, retry và lỗi `504`.
9. Viết README với lệnh build, chạy, cấu hình Codex và curl smoke test.

## Cách kiểm chứng

- `go test ./...` pass.
- Test selector chứng minh account đã hồi quota không được chọn lại giữa cycle.
- Test proxy chứng minh request body giữ nguyên bytes và response stream không bị buffer toàn bộ.
- Test lỗi chứng minh `504` và lỗi mạng không block account.
- Smoke test gọi được `/v1/responses` qua `127.0.0.1`.
- Review log mẫu không có access token hoặc payload nhạy cảm.

## Tiêu chí hoàn thành

- Codex gọi được router qua `http://127.0.0.1:<port>/v1/responses`.
- Payload request được chuyển tiếp nguyên dạng, ngoại trừ header `Authorization`.
- SSE hoặc chunked response được trả về ngay khi upstream phát dữ liệu.
- Test chứng minh account không được chọn lại giữa cycle sau khi hồi quota.
- `504` và lỗi mạng không làm account bị đánh dấu quota.
- Log không chứa token hoặc toàn bộ request body.
- Có lệnh build, chạy, kiểm tra cấu hình và test.

## Câu hỏi mở

Không còn câu hỏi bắt buộc cho MVP.

## Hoãn lại

- Credential store native cho từng hệ điều hành.
- Endpoint quản trị để xem trạng thái account.
- Health check nâng cao và metrics.
- Nhiều upstream hoặc nhiều loại API.
