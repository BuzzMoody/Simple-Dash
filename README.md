# Simple Dash

A stunning, ultra-fast, frosted-glass inspired homelab dashboard. Written in Go and delivered as an extremely lightweight distroless Docker container. 

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./screenshot_dark.png?v=2">
    <source media="(prefers-color-scheme: light)" srcset="./screenshot_light.png?v=2">
    <img alt="Simple Dash Dashboard" src="./screenshot_dark.png?v=2">
  </picture>
</div>

## Features
- **Ultra-Lightweight Backend**: Built on a statically compiled Go backend and packaged in a highly secure `distroless` image.
- **Glassmorphism UI**: Beautiful, dynamic gradients and frosted glass elements natively powered by pure CSS.
- **Native Light/Dark Mode**: Built-in theme toggle that perfectly adjusts gradients, backgrounds, text colours, and shadows.
- **Theme-Aware Logos**: Support for dynamically switching custom SVG/PNG logos based on the active light/dark theme.
- **Live Health Checks**: Automatically polls your internal services every 60 seconds and pushes instant updates to the UI via Server-Sent Events (SSE).
- **Dynamic API Widgets**: Pin beautiful, real-time widgets to your dashboard that fetch live data from your favourite services (Pi-hole, Proxmox, Portainer, etc.).

- **Dynamic Sorting & Grouping**: Instantly toggle between categorical grouping or alphabetical sorting.
- **Real-Time Search**: Built-in, ultra-fast client-side search to quickly filter your services by name, description, or category.
- **Hot-Reloading Configuration**: Edit your configuration file on the fly; the dashboard re-renders automatically without needing to restart the container!
- **Automatic Updates & Changelogs**: Instantly see when a new version is available, and view your current version's changelog directly in the footer.

## Getting Started

### 1. Prepare your Directory

Create a directory on your host machine to store your configuration and custom logos.

```bash
mkdir -p /home/user/simple-dash/logos
```

1. Copy the provided `data/config.example.yaml` into your newly created folder and rename it to `config.yaml`.
2. Add any custom `.png` or `.svg` logo files directly into the `logos/` folder.

### 2. Run the Container

#### Option A: Docker Run

```bash
docker run -d \
  --name simple-dash \
  -p 8888:8888 \
  -v /home/user/simple-dash:/app/data \
  --restart unless-stopped \
  ghcr.io/buzzmoody/simple-dash:latest
```

> **Tip:** Use `ghcr.io/buzzmoody/simple-dash:dev` to run the cutting-edge development build featuring native ES modules, self-describing widgets, and decoupled SSE streaming.

#### Option B: Docker Compose

Create a `docker-compose.yml` file:

```yaml
version: '3.8'

services:
  simple-dash:
    image: ghcr.io/buzzmoody/simple-dash:latest
    container_name: simple-dash
    ports:
      - "8888:8888"
    volumes:
      - /home/user/simple-dash:/app/data
    restart: unless-stopped
```

Start the stack by running:
```bash
docker compose up -d
```

#### Option C: Extended Docker Compose (Healthchecks)

Simple Dash includes a built-in healthcheck for container orchestrators. You can explicitly define this in your `docker-compose.yml` to ensure your orchestrator knows exactly when the dashboard is healthy and ready:

```yaml
version: '3.8'

services:
  simple-dash:
    image: ghcr.io/buzzmoody/simple-dash:latest
    container_name: simple-dash
    ports:
      - "8888:8888"
    volumes:
      - /home/user/simple-dash:/app/data
    restart: unless-stopped
    healthcheck:
      test: ["CMD", "/app/dash", "-healthcheck"]
      interval: 30s
      timeout: 3s
      retries: 3
```

## Keyboard Navigation & Search

Simple Dash features powerful, performance-focused keyboard navigation out of the box:

- **Silent Search**: Start typing anywhere on the dashboard to instantly filter your services. Your keystrokes are automatically captured into the search bar without stealing native focus.
- **Grid Navigation**: Use the `Up`, `Down`, `Left`, and `Right` arrow keys to seamlessly fly through your service cards in any layout. Press `Enter` to open the highlighted service.
- **Quick Focus**: Press `/` to instantly snap your cursor directly into the search bar for native text manipulation or pasting.
- **Quick Clear**: Press `Esc` at any time to instantly clear your current search filter and reset the dashboard view, or click the `X` button in the search bar.

## Configuration Guide (`config.yaml`)

The entire dashboard is driven by a single `config.yaml` file mounted into the `/app/data` directory. If the container cannot find this file upon booting, it will instantly exit with a fatal error.

### Global Settings
```yaml
header: "Homelab"
description: "My personal server dashboard"
header_colors: ["#38bdf8", "#a855f7"]
footer: "\u00a9 2026 Buzz Moody \u00b7 [GitHub](https://github.com/BuzzMoody)"
favicon: "favicon.svg"
new_tabs: true
show_sys_metrics: true
show_only_down: false
show_ping: true
show_weather: false
weather_animate: true
# weather_coords: "-37.81826872134725, 144.96705907138596"
# github_token: "ghp_xxxxxxxxxxxxxxxxxxxxxx"
# tls_ca_file: "/app/data/my-ca.pem"
category_colors:
  enabled: false
  titles: false
```
- `header`: *(String)* The primary title of your dashboard.
- `description`: *(String)* A subtitle displayed inline with the header.
- `header_colors`: *(Array of Strings)* A list of precisely two hex colours (e.g. `["#38bdf8", "#a855f7"]`) to create a custom gradient for your header text. If omitted, falls back to the default theme colours.
- `footer`: *(String)* Custom text to be displayed at the very bottom of the page. Supports standard Markdown links `[text](url)`. Note: HTML entities (like `&copy;`) are not fully supported; use literal Unicode characters (like `©`) instead.
- `favicon`: *(String)* The exact filename of an SVG stored inside your `logos/` directory to be used as the browser tab icon.
- `new_tabs`: *(Boolean)* Default is `true`. Sets whether clicking a service or button opens in a new browser tab or the current one.
- `show_sys_metrics`: *(Boolean)* *(Deprecated)* Default is `true`. When omitted or set to `true`, automatically injects a default host system metrics widget into the widgets bar. To customise icon, naming, or widget ordering, define a `sys_metrics` widget directly under the `widgets:` configuration block instead.
- `show_only_down`: *(Boolean)* Default is `false`. Only display the status dot on services that are offline. Online services will have no dot, keeping the UI cleaner.
- `show_ping`: *(Boolean)* Default is `false`. If set to `true`, the UI will dynamically display the ping latency in milliseconds for healthy online services (appended to tooltips in Grid view, and displayed in the status column in List view), colour-coded based on response time. This option operates entirely independently of `show_only_down`.
- `show_weather`: *(Boolean)* Default is `false`. Fetches and displays the current local temperature and a weather icon in the dashboard subheading. Does not require any API keys.
- `weather_animate`: *(Boolean)* Default is `true`. Toggles the smooth, theme-aware colour animations on the weather icons.
- `weather_coords`: *(String)* (Optional) Hardcode your latitude and longitude as a comma-separated string (e.g. `"-37.81826872134725, 144.96705907138596"`) for the weather module. If omitted, the dashboard will automatically fall back to an IP-based location API to approximate your location without needing browser permissions. **Privacy:** that fallback is a request from your browser to the third-party service `get.geojs.io`, which sees your public IP address; set `weather_coords` to avoid it. The forecast itself always comes from `api.open-meteo.com`.
- `github_token`: *(String)* (Optional) Add your GitHub Personal Access Token to prevent hitting rate limits when the dashboard checks for updates.
- `tls_ca_file`: *(String)* (Optional) Path to a PEM file with your own certificate authority. Services and widgets served with certificates from that CA are then trusted, in addition to the system roots. This is the safer alternative to `insecure: true` for a homelab with its own CA.

**Live reloading and mistakes:** `config.yaml` is watched and re-applied as soon as you save it. If the new file has a problem (a YAML error, an unknown widget `type`, a duplicate widget `id`, a widget without its `url`, a non-numeric threshold, a misspelt label setting…), it is **not applied**: the previous config keeps running and the dashboard shows the problems in a red announcement until the file is fixed. At startup, a broken widget is skipped and reported the same way, so one typo never takes the whole dashboard down.
- `category_colors`: *(Boolean or Object)* Default is `false`. If set to `true`, cards will have uniquely generated colours based on their category. Can also be defined as a nested object to enable additional colouring options:
  - `enabled`: *(Boolean)* Colourises service cards and category title borders.
  - `titles`: *(Boolean)* Colourises the category title text itself to match.

### Announcements
Display highly visible global status alerts or messages at the top of the dashboard.
```yaml
announcements:
  - text: "System maintenance at midnight"
    type: "warning"
```
**Types available:**
- `success` (Green / Online)
- `warning` (Yellow / Alert)
- `outage` (Red / Down)
- *omit* (Default Frosted Purple)

### Quick Action Buttons
Links that appear in the top-right header, perfect for global administrative tools (like your Router or Proxmox nodes).
```yaml
buttons:
  - name: "Router"
    url: "http://192.168.1.1"
    icon: "🌐"
```
**Button Options:**
- `name`: *(String)* The title of the button.
- `url`: *(String)* The destination link.
- `icon`: *(String)* A fallback text emoji if the logo cannot be loaded or is omitted.
- `logo`: *(String)* The filename of an image stored inside your `logos/` directory.
- `logo_light` / `logo_dark`: *(String)* Optional alternative logos that dynamically swap depending on the user's active theme.

### Widgets
Decoupled top-level widgets that monitor services, infrastructure, or host stats independently of service cards. Widgets are rendered in a sleek horizontal row above your services.

```yaml
widgets:
  - name: "Host System"
    type: "sys_metrics"
    icon: "💻"

  - name: "Pi-hole Statistics"
    type: "pihole"
    logo: "pi-hole.svg"
    url: "http://192.168.1.10/admin/api.php"
    link: "http://192.168.1.10/admin" # optional: clicking the card opens this
    auth:
      key: "your_secret_api_key_here"
```

**Widget Options:**
- `name`: *(String)* Custom title for the widget card (displayed in the hover tooltip). If the name matches an existing service card, it automatically inherits the theme-aware logo or icon from that service.
- `type`: *(String)* Widget parser key (e.g. `sys_metrics`, `pihole`, `proxmox`, `portainer`, `qbittorrent`, `jellyfin`, `speedtest`, `homeassistant`, `blocky`, `asxdash`).
- `url`: *(String)* Target API endpoint URL (not required for `sys_metrics`).
- `logo` / `icon`: *(String)* Optional custom logo filename from `logos/` or emoji text.
- `logo_light` / `logo_dark`: *(String)* Optional theme-specific logos.
- `link`: *(String)* (Optional) An `http://` or `https://` URL to open when the widget card is clicked (for example the service's own web UI). Opens in a new tab unless `new_tabs: false`. Without it, the card isn't clickable.
- `auth`: *(Map)* API keys or credentials (`key`, or `username` / `password` for qBittorrent). Never sent to the browser.
- `interval`: *(Duration)* (Optional) How often to poll this widget, e.g. `30s` or `5m`. The minimum is `5s`. Defaults to `10s` (`5m` for `speedtest`, whose results change rarely). Include the unit: a bare number is rejected.
- `insecure`: *(Boolean)* (Optional) Skip TLS certificate verification for this widget only, for services with a self-signed certificate (Proxmox on `:8006`, for example). Prefer `tls_ca_file` if you run your own CA.
- `options`: *(Map)* (Optional) Settings specific to one widget type (see the notes below the table). Never sent to the browser.
- `labels`: *(Map)* Optional customisation for individual metric labels, titles, and colours (also accepts `metrics:`).
  - **Title Overrides**: Provide a custom string to override a label (e.g. `download: "Download"`), or specify `null` for **icon-only** mode (e.g. `uptime: null` or `torrents: { title: null }`).
  - **Single Value Colours**: Set `colour: "primary"`, `"secondary"`, `"green"`, `"red"`, or `"yellow"`. Values smoothly roll with the slot-machine animation and a 50% white-tint flash. Omitted or invalid colours revert to the default text colour.
  - **Stepped Threshold Colours**: Define `warning` and `danger` thresholds with an optional `default` colour (e.g. `warning: 10`, `danger: 25`, `default: "primary"`).
  - **Custom Stepped Values**: Map numeric thresholds directly to colours (e.g. `50: "yellow"`, `150: "secondary"`, `300: "red"`) or provide an explicit `steps:` sequence.

#### Supported Widgets & Metric Keys

| Type | Available Metric Keys | Default Labels | Data Displayed | `url` Required | `auth.key` Required |
|------|------------------------|----------------|---------------|----------------|----------------------|
| `sys_metrics` | `cpu`, `ram`, `uptime` | `CPU`, `RAM`, `Uptime` | System Telemetry | ❌ None (Local Host) | ❌ None |
| `pihole` | `blocked`, `percentage`, `clients` | `Blocked`, `Percentage`, `Clients` | Ads Blocked Today, Blocked %, Clients | v6: `http://<ip>` · v5: `http://<ip>/admin/api.php` | ✅ v6: App Password · v5: API Token |
| `blocky` | `queries`, `blocked` | `Queries`, `Blocked` | DNS Queries & Blocked count with % (e.g. `250 (25.0%)`) | `http://<ip>:4000/api/stats` | ❌ None |
| `proxmox` | `cpu`, `ram` | `CPU`, `RAM` | Node CPU & RAM Usage | `https://<ip>:8006/api2/json/nodes/<node>/status` | ✅ `PVEAPIToken=User@pam!ID=Secret` |
| `portainer` | `running`, `stopped` | `Running`, `Stopped` | Container Counts | `http://<ip>:9000/api/endpoints/1/docker/containers/json` | ✅ API Token |
| `qbittorrent`| `download`, `upload`, `torrents` | `Down`, `Up`, `Torrents` | Speeds & Torrent Count | `http://<ip>:8080` | Optional: `auth.username` / `auth.password` (or bypass auth for your subnet) |
| `jellyfin` | `streams` | `Active Streams` | Active Streaming Sessions | `http://<ip>:8096/Sessions` | ✅ API Token |
| `speedtest` | `ping`, `download`, `upload` | `Ping`, `Down`, `Up` | Latency & Network Speeds | `http://<ip>:<port>/api/v1/results/latest` | ✅ API Token (if used) |
| `homeassistant`| `state` | `State` | Entity State | `http://<ip>:8123/api/states/<entity_id>` | ✅ Long-Lived Access Token |
| `asxdash` | `value`, `change` | `Value`, `Today` | ASXDash Portfolio Value & Today's Gain/Loss | `http://<ip>:8085` (or the full `/api/widget/summary` path) | ❌ None |

> **Note for ASXDash:** The ASXDash widget reads ASXDash's `GET /api/widget/summary` endpoint. ASXDash formats every figure itself (truncated, never rounded), so the widget shows them as they are. `Today` shows the dollar change followed by the percentage, e.g. `+$456.78 (+0.37%)`. It turns green for a gain and red for a loss (following the dollar change, which can move while the truncated percentage still reads `0.00%`), and stays the default text colour when flat; a `labels:` colour or threshold you set still takes priority. Before the first price of the trading day the day reads as flat, and outside trading hours it shows the last session's change.

> **Note for Pi-hole:** Pi-hole v6 replaced the old `admin/api.php` with a REST API. Point `url` at your Pi-hole (`http://<ip>`, `http://<ip>/admin` also works) and put an **app password** (Settings → Web interface / API) in `auth.key`; the widget logs in once and reuses the session. A `url` ending in `api.php` keeps using the v5 API. To force a version, add `options: { version: 5 }` or `options: { version: 6 }`.

> **Note for qBittorrent:** Point `url` at the Web UI (`http://<ip>:8080`; the old `.../api/v2/sync/maindata` URL still works). Speeds come from `/api/v2/transfer/info`, and the torrent count is kept with incremental sync updates, so the full torrent list is downloaded once rather than every poll. If the Web UI needs a login, set `auth.username` and `auth.password`.

> **Note for Blocky:** The Blocky widget queries the `/api/stats` endpoint, which requires statistics collection to be enabled in your Blocky configuration per the [Blocky Statistics Documentation](https://0xerr0r.github.io/blocky/latest/configuration/#statistics).

### Services
Your primary application cards. The dashboard automatically monitors the `url` via HTTP GET requests every 60 seconds to display live health dots.

```yaml
services:
  - name: "Pi-Hole"
    url: "http://192.168.1.10/admin"
    category: "Infrastructure"
    logo: "pi-hole.svg"
    description: "Network-wide Ad Blocking"

  - name: "Plex"
    url: "http://10.0.0.5:32400"
    category: "Media"
    logo: "plex.svg"
    icon: "🍿"
    description: "Main media streaming server"
```

**Service Options:**
- `name`: *(String)* The title of the application.
- `url`: *(String)* The destination link when the card is clicked and used for backend health checks.
- `category`: *(String)* The group this service belongs to. Used when grouping mode is enabled.
- `pinned`: *(Boolean)* (Optional) Default is `false`. If set to `true`, the service will be pinned to a special 'Favourites' group at the very top of the dashboard.
- `logo`: *(String)* The exact filename of an image stored inside your local `logos/` directory.
- `logo_light` / `logo_dark`: *(String)* Optional alternative logos that dynamically swap depending on the user's active theme.
- `icon`: *(String)* A fallback text emoji if the logo cannot be loaded or is omitted.
- `description`: *(String)* (Optional) A brief description that elegantly floats in a frosted tooltip whenever a user hovers over the card.
- `insecure`: *(Boolean)* (Optional) Skip TLS certificate verification for this service's health check only (self-signed certificates). Without it, a service whose certificate isn't trusted shows as down.

#### Widget freshness
Each widget card shows whether its data is current. If a fetch fails after the widget has worked, the last values stay on screen, dimmed, with an amber badge saying how old they are (for example `⚠ 3m ago`); hover the card to see why (`HTTP 401 – check the API key or credentials`, `Timed out`, `TLS certificate not trusted…`). A widget that has never fetched successfully shows `✕ Unavailable`. While the dashboard's live-update connection is down, all widget values and service status dots are dimmed until it reconnects.

---

### Migration Guide & Deprecations

Simple Dash has unified all widget configuration into a top-level `widgets:` block. Legacy nested `widget:` configurations under `services:` and the legacy `show_sys_metrics` global toggle are deprecated and tracked in [`DEPRECATED.md`](DEPRECATED.md).

#### Backward Compatibility Notice
Existing configurations with nested service widgets or `show_sys_metrics` continue to work automatically without crashing. Simple Dash normalises them at boot time into top-level widgets while logging deprecation notices to help you migrate.

#### 1. Migrating Nested Service Widgets
**Before (Legacy Nested Syntax):**
```yaml
services:
  - name: "Pi-Hole"
    url: "http://192.168.1.10/admin"
    category: "Infrastructure"
    logo: "pi-hole.svg"
    widget:
      type: "pihole"
      url: "http://192.168.1.10/admin/api.php"
      auth:
        key: "your_api_key"
```

**After (Unified Top-Level Syntax):**
```yaml
widgets:
  - name: "Pi-Hole"
    type: "pihole"
    logo: "pi-hole.svg"
    url: "http://192.168.1.10/admin/api.php"
    auth:
      key: "your_api_key"

services:
  - name: "Pi-Hole"
    url: "http://192.168.1.10/admin"
    category: "Infrastructure"
    logo: "pi-hole.svg"
```

#### 2. Migrating System Metrics
**Before:**
```yaml
show_sys_metrics: true
```

**After:**
```yaml
widgets:
  - name: "System"
    type: "sys_metrics"
    icon: "💻"
```

## Security Note

**Simple Dash has no built-in authentication.** The public-facing configuration—including service names, URLs, descriptions, and categories—is exposed via the unauthenticated `/api/config` endpoint. Widget credentials (`auth` keys, tokens, and passwords) and internal widget URLs are **never** sent to the browser.

The live status stream (`/api/status/stream`) only answers pages served by the dashboard itself: requests from other websites are refused, so a page you visit elsewhere cannot read your service status or widget values through your browser. Credentials that some APIs take in the URL (such as Pi-hole v5's `?auth=`) are removed from log messages.

**Many open tabs:** each dashboard tab keeps one live connection open. Over plain HTTP/1.1 browsers allow only 6 connections per host, so a 7th tab (or other requests from the same tabs) can stall. Serving the dashboard through an HTTPS reverse proxy (which uses HTTP/2) removes the limit.

This dashboard is designed to be run safely within an internal homelab environment (LAN or VPN). If you intend to expose Simple Dash to the public internet, you **must** place it behind a reverse proxy with an authentication layer (such as Authelia, Authentik, Tailscale, or Cloudflare Access).

---
*Built with Go & Vanilla JS*
