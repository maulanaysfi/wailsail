<p align="center">
  <img src="icon.png" alt="wailsail icon" width="112" />
</p>

<h1 align="center">wailsail</h1>

<p align="center">
  <strong>Lightweight Kubernetes desktop client built with Go, Wails v3, and Svelte 5</strong><br />
  <em>Sail as far as you can, Captain! These nodes are in your control!</em>
</p>

<p align="center">
  <a href="#highlights">Highlights</a> ·
  <a href="#installation">Installation</a> ·
  <a href="#development">Development</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

---

**`wailsail`** connects straight to your Kubernetes clusters via `k8s.io/client-go` using your existing kubeconfigs, with no proxy server or Electron bundle required.

It gives you a fast, single-binary desktop UI for day-to-day cluster work: checking cluster health and resource usage, browsing and editing resources, managing Helm releases, following logs, opening container shells, and forwarding ports from one window.

## Highlights

### Cluster Health Overview

Track health across Nodes, workloads, storage, optional `cert-manager.io` / `argoproj.io` / `Helm` releases (with drift-aware status), and recent warnings or container restarts filterable by `1h`, `7h`, or `24h`.

![Overview Health showing cluster health cards and recent warning events](img/overview-health.png)

### Cluster Resources Overview

Monitor cluster-wide CPU, memory, and pod usage and allocation, highest/average/lowest Node usage, and per-namespace workload usage scaled to cluster allocatable capacity.

![Overview Resources showing cluster usage, allocation, node summary, and namespace workloads](img/overview-resource.png)

### Detail Drawer & Multi-Tab Inspection

Inspect metadata (copyable labels with 3-line collapse), annotations, curated specs, YAML-like indented trees for `HTTPRoute`/`Ingress`/CRDs, `Resolved Services`/`Resolved Pods`, masked `Secret`/`ConfigMap` data, conditions, and events alongside the live watch table, or open any resource in its own full-page tab with independent Back/Forward history and preserved scroll position.

| Split View | Full-Page Tab |
| :---: | :---: |
| ![Service detail drawer in split view alongside the resource table](img/detaildrawer-half.png) | ![StorageClass detail drawer open in full-page multi-tab mode](img/detaildrawer-full-tab.png) |

### Logs & Container Shell Dock

Follow container or aggregated workload logs (with timestamps, tail, wrap, pause, reconnect, and line filtering) and open interactive `@xterm/xterm` shells side-by-side in a persistent bottom dock with clean EOF termination and context-switch confirmation.

| Container Logs | Interactive Shell |
| :---: | :---: |
| ![Pod logs viewer docked below the Pods table with timestamps and CPU/memory meters](img/logs.png) | ![Interactive container shell docked below the Pods table](img/shell.png) |

### More Features

- **Multi-Cluster & Custom Kubeconfigs**. Merges `~/.kube/config`, `$KUBECONFIG`, and custom files or folders, remembers per-context namespaces, and monitors live connection health.
- **Discovery-Driven Sidebar & Helm Releases**. Automatically discovers built-in and custom resources (`CRDs`), groups low-frequency native plumbing under `System`, and manages in-cluster **Helm Releases** (revision history, User/Merged values, async drift `Sync Status`, Values edit → Upgrade, Sync, Rollback, rendered Manifest, and Uninstall).
- **Live Watch Tables & Node Actions**. Streams `meta.k8s.io/v1` tables with batched updates, draggable/resizable columns, live Pod and Node CPU/memory usage meters, boolean & `HTTPRoute` `Accepted`/`Resolved` columns, and Node `Cordon`/`Uncordon`/`Drain` (with options modal).
- **Port Forwarding & Preferences**. Forward Pod or Service ports to `127.0.0.1`, switch Light/Dark/System themes, and scale the UI (`50%`–`150%`).

## Installation

### Prebuilt Binaries

Download the latest binary and `SHA256SUMS` from [GitHub Releases](https://github.com/maulanaysfi/wailsail/releases), then verify the checksum before running:

```bash
# Linux
sha256sum -c --ignore-missing SHA256SUMS

# macOS
shasum -a 256 -c --ignore-missing SHA256SUMS
```

```powershell
# Windows (PowerShell)
Get-FileHash .\wailsail-<version>-windows-amd64.exe -Algorithm SHA256
```

### Build from Source

Requires **Go 1.26+**, **Node.js & npm**, and the **[Wails v3 CLI](https://v3.wails.io/)**.

On Linux, CGO build dependencies for **GTK4** and **WebKitGTK 6.0** are also required:

```bash
# Ubuntu / Debian
sudo apt install -y build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev

# Arch Linux
sudo pacman -S --needed gcc pkgconf gtk4 webkitgtk-6.0

# Fedora
sudo dnf install -y gcc pkgconf-pkg-config gtk4-devel webkitgtk6.0-devel
```

Verify your toolchain, clone the repository, and build:

```bash
go version
node --version
npm --version
wails3 version

git clone https://github.com/maulanaysfi/wailsail.git
cd wailsail
./scripts/build.sh
```

Validated binaries and `SHA256SUMS` are written to `bin/dist/`.

## Development

```bash
# Live development mode
wails3 dev

# Validate and run frontend + Go tests only
./scripts/build.sh --test-only

# Full validate, test, desktop build, and SHA256SUMS
./scripts/build.sh
```

See [AGENTS.md](AGENTS.md) for architecture and service contracts, [CONTRIBUTING.md](CONTRIBUTING.md) for contribution guidelines, and [RELEASE.md](RELEASE.md) for versioning and release steps.

## Reporting an Issue

Open an issue on [GitHub Issues](https://github.com/maulanaysfi/wailsail/issues) with steps to reproduce, your OS and Kubernetes version, and screenshots if relevant.

Attach the application log file if the issue involves errors or crashes:

- **Linux**: `~/.config/wailsail/wailsail.log` (or `$XDG_CONFIG_HOME/wailsail/wailsail.log`)
- **macOS**: `~/Library/Application Support/wailsail/wailsail.log`
- **Windows**: `%AppData%\wailsail\wailsail.log`

Review the log and remove any sensitive cluster details before sharing.

## Credits & Licenses

Licensed under [MIT](LICENSE). Built with [Go](https://go.dev/) (BSD-3-Clause), [Wails v3](https://v3.wails.io/) (MIT), [Svelte 5](https://svelte.dev/) (MIT), and [Google Sans Flex](frontend/public/fonts/OFL.txt) (SIL OFL 1.1).
