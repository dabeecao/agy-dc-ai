<p align="right">
  <a href="README.md">English</a> · <strong>Tiếng Việt</strong>
</p>

# agy-dc-ai

Dùng các model của **[DC AI](https://dc-ai.dabeecao.org)** (`https://dc-ai.dabeecao.org/v1`) ngay trong **Google Antigravity** chính thức (App 2.0, IDE và CLI).

`agy-dc-ai` gồm một gateway chạy cục bộ (loopback) và plugin sidecar **DC AI Studio** cho Antigravity. Chỉ cần dán API key DC AI một lần, toàn bộ model chat của DC AI sẽ xuất hiện trong model picker cạnh Gemini/Claude gốc, trong các slot Orchestrator/Executor và trong `/swarm`. Không vá binary Antigravity; mọi traffic giữa Antigravity và gateway chỉ đi qua `127.0.0.1:24190`.

> Dựa trên kiến trúc của [minhdevtry/agy-byom](https://github.com/minhdevtry/agy-byom) (MIT), rút gọn chỉ còn DC AI. Cách nhận diện năng lực model theo [dabeecao/dc-ai-copilot](https://github.com/dabeecao/dc-ai-copilot).

## Tính năng

- **Một key, mọi model.** Lấy `GET /v1/models` từ DC AI, lọc bỏ embedding/TTS/tạo ảnh, sync phần còn lại vào Antigravity. Khi `Refresh` vẫn giữ lựa chọn bật/tắt của bạn.
- **Reasoning đúng định dạng DC AI theo từng họ model:**
  | Họ model | Trường gửi lên DC AI |
  |---|---|
  | Claude 4.6+ / 5 (adaptive) | `thinking: {type: "adaptive"}` + `output_config.effort` |
  | Claude 4.0–4.5 (manual) | `thinking: {type: "enabled", budget_tokens}` |
  | Mistral reasoning | `reasoning_effort` |
  | DeepSeek, GPT, Gemini, Grok, GLM, khác | `thinking: {type: "enabled"/"disabled"}` + `reasoning_effort` |
  Mức effort được kẹp theo thang model hỗ trợ; chỉ gửi "tắt" cho model thật sự tắt được thinking.
- **Chọn Chat Completions hoặc Responses:** chọn endpoint (`/v1/chat/completions` hoặc `/v1/responses`) ở **Studio → Account** (hoặc `agy-dc-ai models endpoint …`).
- **Đủ mọi mức suy luận trong picker:** hiển thị toàn bộ thang mức của từng model theo dc-ai-copilot, gồm `None` cho model tắt được thinking và `Max` (vd. DeepSeek: None · Low · High · Max); mức mặc định của model được chọn sẵn.
- **Dịch chuẩn Antigravity:** Gemini wire ⇄ OpenAI Chat Completions / Responses, có streaming, tool call, ảnh, `reasoning_content` hiển thị như thought và được replay ở lượt tool call, thống kê cache.
- **Chọn model nào chạy model đó:** không có smart routing hay fallback sang model khác; mỗi request đi đúng model bạn chọn trong Antigravity (lỗi tạm thời 429/5xx chỉ retry trên chính model đó).
- **Vision cho model chỉ-text:** khi model không đọc được ảnh (vd. DeepSeek) nhận ảnh/video, request đó được chuyển sang model vision (bật mặc định; bật/tắt và chọn model ở Studio → Settings → **Vision**).
- **Bảng hạn mức & chi phí giống dc-ai-copilot:** chu kỳ hiện tại (đã dùng / giới hạn / còn lại, đếm ngược reset), hạn mức hôm nay và tỉ lệ dùng, số dư khả dụng, gói/giới hạn, bảng chi phí các chu kỳ gần đây — lấy từ DC AI gateway (`/v1/dashboard/billing/subscription`, `/v1/usage` và các đường dẫn dự phòng). Thiếu dữ liệu sẽ hiện "—", không bịa số 0. Có trong tab **Usage** của Studio, lệnh `agy-dc-ai usage` và MCP tool `dcai_billing`.
- **DC AI Studio** (Models · Account · Usage · Activity · Settings) theo theme Antigravity, cùng các MCP tool chỉ-đọc (`dcai_status`, `dcai_stats`, `dcai_billing`).
- **An toàn:** admin API chỉ loopback (chống DNS rebinding/CSRF), API key lưu trong vault `0600` và luôn bị che, không log prompt, có backup `.agy-dc-ai.bak` và `uninstall` sạch.

## Cài đặt (build từ source, Go 1.26+)

```bash
git clone https://github.com/dabeecao/agy-dc-ai.git && cd agy-dc-ai
./install.sh            # Windows: .\install.ps1
```

## Kết nối DC AI

**Trong Antigravity:** mở **DC AI Studio** (pane bên phải) → **Account** → dán API key → **Save key & load models**. Khởi động lại Antigravity một lần nếu panel báo settings đã thay đổi.

**Từ terminal:**

```bash
export DC_AI_API_KEY=sk-...
agy-dc-ai login                 # lưu key, lấy model, sync Antigravity
agy-dc-ai models list
agy-dc-ai models refresh        # cập nhật khi DC AI thêm model mới
agy-dc-ai models disable gemini-3.6-flash
agy-dc-ai usage                 # hạn mức, số dư, chi phí các chu kỳ gần đây
agy-dc-ai models endpoint responses   # dùng /v1/responses (hoặc: chat)
agy-dc-ai test --model claude-sonnet-4-6
agy-dc-ai doctor
```

## Mở khoá Orchestrator/Executor cho tài khoản free

Tuỳ chọn: **DC AI Studio → Settings → Unlock Orchestrator mode** hoặc `agy-dc-ai sync-antigravity --unlock-orchestrator`. Chỉ chèn catalog phía client, không đọc token OAuth Google.

## Gỡ cài đặt

```bash
agy-dc-ai uninstall            # gỡ service, hook và model khỏi settings Antigravity
agy-dc-ai uninstall --purge    # xoá luôn vault, metrics và plugin
```

## Giấy phép

[MIT](LICENSE). Có mã nguồn phái sinh từ [agy-byom](https://github.com/minhdevtry/agy-byom) (MIT).
