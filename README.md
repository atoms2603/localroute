# LocalRoute

LocalRoute is a small local account router for OpenAI Codex. It runs on `127.0.0.1`, selects one authenticated Codex account, forwards the original request, and streams the response back.

## Install

After the npm package is available:

```powershell
npm install -g localroute
```

Verify the installation:

```powershell
localroute version
```

## Run

Start LocalRoute from any CMD or PowerShell window:

```text
localroute
```

LocalRoute starts the server and opens the dashboard at [http://127.0.0.1:8787/](http://127.0.0.1:8787/).

Run without opening a browser:

```text
localroute --no-open
```

Stop the router with `Ctrl+C`.

## Add an account

1. Open the dashboard.
2. Select **Providers**.
3. Click **Add account**.
4. Complete the official OpenAI sign-in flow.
5. Return to the dashboard after the callback page reports success.

Tokens are stored in `%APPDATA%\localroute\accounts.dat` using Windows DPAPI. They are not written to the dashboard or to logs.

## Use LocalRoute with Codex

Start LocalRoute first:

```cmd
localroute
```

Open the Codex configuration file from CMD:

```cmd
notepad "%USERPROFILE%\.codex\config.toml"
```

Add this line at the top of the file:

```toml
openai_base_url = "http://127.0.0.1:8787/v1"
```

If `openai_base_url` already exists, edit that line instead of adding a duplicate. Save the file, close Codex completely, and **restart Codex** so it reloads the configuration. Keep your current provider unchanged, then use Codex normally.

LocalRoute uses HTTP streaming. If Codex tries WebSocket first, LocalRoute returns `426` so Codex can switch to HTTP POST. This handshake does not use an account or count as a proxy request.

LocalRoute supports:

- `POST /v1/responses`, including the `image_generation` tool
- `POST /v1/images/generations`
- Streaming responses
- Account rotation on `401`, `403`, and `429`
- A no-return-to-recovered-account cycle policy

The router keeps the request body, system prompt, tools, reasoning settings, and output unchanged.

LocalRoute accepts up to 64 MiB per request by default. If an older installation reports a local `413`, set `failover.max_body_bytes` to `67108864` in `%APPDATA%\localroute\router.json` and restart LocalRoute. Upstream limits still apply.

## Dashboard controls

- **Providers** lists accounts and provides **Re-authenticate**, **Force use**, and drag-and-drop priority ordering.
- **Quota monitoring** shows remaining 5-hour and 7-day quota with reset times.
- **Proxy logs** refreshes frequently and keeps the latest 50 entries.

## Build from source

Go 1.22 or newer is required.

```powershell
go build -trimpath -ldflags="-s -w" -o .\bin\account-router.exe .\cmd\router
powershell -ExecutionPolicy Bypass -File .\install.ps1
```

Then run:

```text
localroute
```

## Security

LocalRoute binds only to `127.0.0.1`. Do not expose it to a LAN without adding authentication. Account usage must comply with the terms of the service and the account type being used.
