# Changelog

All notable changes to **`wailsail`** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

## [0.4.4-beta] - 2026-12-29

### Changed
- **DetailDrawer Action Buttons (`DetailDrawer.svelte`, `style.css`)**: Replaced the generic refresh icon button with a yellow rollout/restart icon button for restartable workload controllers (`Deployment`, `StatefulSet`, `DaemonSet`), removed the refresh button on other resources, and moved `Scale` into the right-side action icon group using an up/down arrow icon (`Icon name="scale"`).

### Fixed
- **Pod Related Services Context Menu (`DetailDrawer.svelte`)**: Enabled right-click context menu (`RowContextMenu`) on matching `Service` rows inside Pod `DetailDrawer`.

### Fixed
- **DetailDrawer Reload Loop & Edit Guards (`DetailDrawer.svelte`, `store.svelte.ts`)**: Stopped infinite reload loops on 404/403/500 errors by tracking `reconnectNonce` changes, scoped `Escape` and `editOnOpen` to the visible tab/object, and prompted before discarding unsaved YAML/values edits.
- **DrainNodeModal Grace Period & Escape (`DrainNodeModal.svelte`, `format.ts`, `App.svelte`)**: Handled numeric `<input type="number">` values cleanly in `DrainNodeModal` (`parseDrainGracePeriod`) and closed the drain modal on `Escape`.
- **Helm Decoding, Watch Ordering, Hooks & Revision Commits (`internal/kube/service.go`, `helm.go`, `helm_watch.go`, `helm_render.go`)**: Decoded manifest integers as `int64` via `Unstructured.UnmarshalJSON` (fixing multi-replica drift false positives and 409 rebase), strictly selected the highest revision for 10+ revision releases and cancelled stale sync checks on relist, excluded `helm.sh/hook` templates during chart upgrades, created `v<N+1>` release Secrets before superseding prior `deployed` revisions, and reported `"Unknown"` sync status on partial fetch errors or timeouts.
- **RPC Timeouts, Watch Backoff & Stream Cleanup (`internal/kube/`, `internal/logs/aggregate.go`, `internal/portforward/portforward.go`)**: Bounded one-shot Kubernetes RPCs with context timeouts, added backoff on immediate clean watch EOFs, used `stream.Registry`'s `done` callback in `StartWorkload` so reused stream IDs do not cancel replacement streams, cleared overview caches and closed idle HTTP connections on kubeconfig reload, and preserved semantically required empty maps (e.g. `NetworkPolicy.spec.podSelector: {}`) in `NeatObject`.
- **Table Sorting, Event Scrolling & UI State (`ResourceTable.svelte`, `DetailDrawer.svelte`, `store.svelte.ts`, `ControlledPodsSection.svelte`)**: Fixed Node `CPU Usage` / `Memory Usage` sorting, stabilized scrolling when Event messages are expanded, paused hidden-tab metric polling and `ControlledPodsSection` watches, resolved overwritten `confirm()` promises, used `jumpToResource` for `Resolved Pods`, and cleaned up dock sessions on `reloadContexts`.
- **Cluster Overview & CI Releases (`internal/kube/overview.go`, `internal/kube/service.go`, `.github/workflows/ci.yml`)**: Avoided caching failed `ClusterHealth` snapshots, cached per-release Helm sync checks for 60s, separated Node vs Pod metrics availability in `ClusterResources`, parallelized `resolvePodsForServices`, marked prerelease tags with `--prerelease` in CI, and verified `scripts/version` sync.

### Changed
- **Frontend & Backend Cleanup (`internal/kube/overview.go`, `yamlHighlight.ts`, `YamlEditor.svelte`, `dom.ts`, `style.css`, `specs.ts`)**: Removed dead code and duplicate JSON decoding, hoisted delimiter checks in `yamlHighlight.ts` with a plain-text fallback for large YAML (>80 KB), consolidated `ResizeObserver` overflow detection into shared `observeOverflow` with `cancelAnimationFrame` cleanup, and removed the unused AppImage helper script.

## [0.4.3-beta] - 2026-12-29

### Added
- **Application Log File (`internal/settings/applog.go`, `main.go`, `store.svelte.ts`)**: Wrote application logs to `<UserConfigDir>/wailsail/wailsail.log` (same directory as `settings.json`), rotating to `wailsail.log.1` at 5 MiB, mirroring output to stderr, and bridging frontend `warn`/`error` toasts via `Settings.Log`.

### Fixed
- **Blank App Log on Windows GUI Builds (`internal/settings/applog.go`, `main.go`)**: Replaced `io.MultiWriter(os.Stderr, f)` (which stopped before writing to `wailsail.log` when `os.Stderr` had no valid handle on Windows GUI builds) with a best-effort writer that always writes to the log file, and passed the same writer to Wails' `slog.Logger`.
- **Windows WebView2 User Data Path (`main.go`)**: Set `Windows.WebviewUserDataPath` to the `wailsail` config directory so `EBWebView` is stored alongside `settings.json` and `wailsail.log` instead of under a binary-named directory.
- **Page Tab Reload on Switch (`App.svelte`)**: Kept all open `pageTabs` mounted (hiding inactive tabs with `display: none`) so switching between tabs preserves loaded data, expanded sections, drafts, and scroll position without refetching.

### Added
- **Ingress Resolved Services & Resolved Pods (`internal/kube/service.go`, `DetailDrawer.svelte`, `specs.ts`)**: Added `Resolved Services` and `Resolved Pods` sections to `Ingress` `DetailDrawer`, reusing the shared backend service-to-pod resolver and double-click navigation.
- **DetailDrawer Label Copy Buttons & 3-Line Collapse (`DetailDrawer.svelte`)**: Added a copy icon button inside every label chip (copying `key=value`) and capped label chips to 3 lines with a `Show more` / `Show less` toggle when overflowing.

### Fixed
- **Resolved Services Heading (`DetailDrawer.svelte`)**: Renamed `Resolved Service` section heading to `Resolved Services`.
- **Duplicate Selectors on Tree-Rendered Objects (`DetailDrawer.svelte`)**: Removed the duplicate selector chip grid below `HttpRouteSpec` so `NetworkPolicy` and other tree-rendered objects show selectors only once in the YAML-like tree.

### Changed
- **Sidebar Native Resource Grouping (`resources.ts`)**: Placed `CSIDriver`, `CSINode`, and `CSIStorageCapacity` under `Storage`, `CertificateSigningRequest` under `Access`, and grouped `APIService`, `ValidatingWebhookConfiguration`, `MutatingWebhookConfiguration`, and all remaining native Kubernetes API kinds (e.g. `ControllerRevision`, `Lease`, `RuntimeClass`, `FlowSchema`, `PriorityLevelConfiguration`) under a collapsed-by-default `System` section.
- **YAML-Like Spec Tree for All CRDs & Newline List Values (`HttpRouteSpec.svelte`, `DetailDrawer.svelte`, `specs.ts`, `crdSpecs.ts`)**: Extended the indented spec & status tree (`buildGenericObjectSections`) to all non-curated objects and CRDs (such as `Gateway`, `GatewayClass`, `Cilium*`, etc.), rendered array list items with an inline `-` prefix (no `#1` newline header), and switched comma-separated array lists in curated summary rows to one item per line (`\n`).

### Fixed
- **Helm Release Health Drift (`internal/kube/overview.go`)**: Treated `Desynced` deployed Helm releases as unhealthy on `Overview / Health` by checking latest-release manifests (cached by `ResourceVersion` and pruned automatically) against live cluster state with bounded concurrency.

## [0.4.2-beta] - 2026-12-23

### Added
- **Pod DetailDrawer Node Link & Matching Services (`internal/kube/service.go`, `DetailDrawer.svelte`, `specs.ts`, `crdSpecs.ts`)**: Made Pod `Node` names single-clickable (underlined on hover) to open the related `Node`, and added a `Service` section between `Conditions` and `Events` listing same-namespace Services whose selector matches the Pod's labels (double-click to open).
- **HTTPRoute & Ingress DetailDrawer Specs & Resolved Pods (`HttpRouteSpec.svelte`, `DetailDrawer.svelte`, `specs.ts`, `internal/kube/service.go`)**: Rendered `HTTPRoute` and `Ingress` `spec` and `status` with YAML-like indentation (no `-` list markers, line spacing aligned with `Metadata`, per-item `Show more` / `Show less` toggles), plus `Resolved Service` and `Resolved Pods` sections on `HTTPRoute` with double-click navigation.
- **Node Cordon, Drain Modal & Usage Columns (`internal/kube/nodes.go`, `DrainNodeModal.svelte`, `RowContextMenu.svelte`, `DetailDrawer.svelte`, `ResourceTable.svelte`)**: Added `Cordon` / `Uncordon` and `Drain` (with a checklist modal for `Ignore DaemonSets`, `Delete emptyDir data`, `Force`, `Disable Eviction API`, and optional grace period) to Node context menu and `DetailDrawer`, and added `CPU Usage` and `Memory Usage` columns on the `Nodes` table.
- **Helm Release Status & Sync (`internal/kube/helm.go`, `internal/kube/helm_watch.go`, `HelmReleaseOverview.svelte`, `DetailDrawer.svelte`, `ResourceTable.svelte`, `format.ts`)**: Made release sync validation asynchronous (`HelmReleaseStatus` and background `runHelmWatch` checks with bounded concurrency), compared desired manifest objects against live cluster state (`spec.replicas`, container images, `ConfigMap`/`Secret` `data`, `Service` `type`/`ports`, and missing resources) to report `Synced` (green) or `Desynced` (yellow) with drift details, added a `Sync Status` column on `Helm / Releases`, and kept the `Sync` button with confirmation prompt.
- **HTTPRoute Accepted/Resolved Columns & Boolean Coloring (`internal/kube/table.go`, `internal/kube/watch.go`, `ResourceTable.svelte`)**: Added `Accepted` and `Resolved` boolean columns on `HTTPRoute` derived from `status.parents[].conditions`, and colored boolean cell values across all resource tables (`true` green, `false` red).
- **Dynamic Loading Animations (`MorphLoader.svelte`, `DetailSkeleton.svelte`)**: Replaced text loading indicators with a shimmer skeleton in `DetailDrawer` (`Overview`, `YAML`, `Manifest`) and a centered morphing square across workspace views (`App.svelte`, `ResourceTable`, `OverviewHealth`, `OverviewResources`, `HelmReleaseOverview`, `BottomDock`), respecting `prefers-reduced-motion`.

### Changed
- **Network Sidebar Group (`resources.ts`)**: Moved `GatewayClass`, `Gateway`, and `HTTPRoute` into the `Network` section (unavailable CRDs remain hidden automatically when absent from cluster discovery); kept `CiliumNetworkPolicy` and `CiliumClusterwideNetworkPolicy` under their `cilium.io` CRD section.

### Fixed
- **Graceful Shell Session Termination (`internal/exec/exec.go`)**: Sent EOF (`\x04`) and waited up to 300ms for the remote stream to exit before closing `stdin` and cancelling the context, preventing orphaned shell processes in containers.
- **Context Switch Dock Prompt (`store.svelte.ts`)**: Prompted `"Switch context and close N open dock session(s)?"` before switching contexts when logs or shell tabs are open, closing all dock sessions if confirmed and aborting the switch if cancelled.
- **Disconnected Resource Metrics Fallback (`format.ts`, `ResourceTable.svelte`, `DetailDrawer.svelte`, `specs.ts`)**: Displayed muted `N/A` (no bar) when disconnected from the cluster, and muted `Req` / `Lim` labels (`Req X / Lim Y`) when connected without `metrics-server`.
- **Node Action Icons (`Icon.svelte`, `DetailDrawer.svelte`, `RowContextMenu.svelte`)**: Moved `Cordon` (pause icon), `Uncordon` (play icon), and `Drain` (slash-circle icon) to the icon button group in Node `DetailDrawer` and reused the matching icons in the Node right-click menu.

## [0.4.1-beta] - 2026-12-21

### Fixed
- **Windows Process Name (`build/windows/info.json`)**: Set `FileDescription` to `"wailsail"` so Windows Task Manager displays the app name instead of the description.
- **Overview / Health Recent Events Object Navigation (`store.svelte.ts`, `OverviewHealth.svelte`, `internal/kube/service.go`)**: Cleared `overviewPage` when navigating from `Recent events`, made only the object name button single-clickable (leaving the rest of each row unclickable), and verified object existence with `Kube.CheckObject` so deleted or rolled-out targets show an error toast with the reason instead of opening an empty drawer.

### Changed
- **Overview / Health Query Optimization (`internal/kube/overview.go`, `OverviewHealth.svelte`)**: Filtered cluster `Events` server-side with `type=Warning`, switched Helm health listing to metadata-only `PartialObjectMetadataList` (falling back to full Secret decode when labels are absent), cached optional CRD `RESTMapping` lookups (5m TTL), cached the 24h `ClusterHealth` snapshot for 10s so `1h`/`7h`/`24h` switches run instantaneously, and raised the background poll interval from 5s to 10s.
- **Overview / Health Full-Width Bars & Message Truncation (`OverviewHealth.svelte`)**: Rendered health bars at 100% width with green healthy + yellow unhealthy segments (or full red when 0 healthy), and clamped `Recent events` messages to 2 lines with a toggleable `…` expand/collapse button shown only when truncated.
- **Cluster / Events Colors & Message Toggle (`ResourceTable.svelte`, `format.ts`)**: Colored `Type` (`Warning` yellow, `Normal` muted) and `Reason` (matching `Type`, red for critical failure reasons like `Failed*`, `BackOff`, `OOMKilled`, `Evicted`, and `Unhealthy`), and added a right-aligned toggleable `…` button on truncated `Message` cells for inline row expansion.

## [0.4.0-beta] - 2026-12-02

### Added
- **Overview Sidebar Section (`Health` & `Resources`) (`internal/kube/overview.go`, `OverviewHealth.svelte`, `OverviewResources.svelte`, `Sidebar`, `TopBar`, `store.svelte.ts`)**: Added a cluster-wide `Overview` section at the top of the resource sidebar with `Health` (resource health cards, optional `cert-manager.io` / `argoproj.io` / `Helm` cards, card drill-down navigation, hiding empty resource cards, and `Recent events` filterable by `1h`/`7h`/`24h`) and `Resources` (cluster `Usage` and `Allocation`, full-height `Nodes` highest / average inclusive of min/max / lowest cards with `Highest usage` / `Lowest usage` badges, and per-namespace `Workloads` table scaled to cluster capacity with double-click navigation to namespace `Pods`, set as the default home page on launch and context switches and integrated with Back/Forward history).

## [0.3.3-beta] - 2026-12-02

### Added
- **Bottom Bar Context Chip (`App.svelte`)**: Displayed the active kubeconfig context name in a truncated pill next to the cluster version chip on the bottom status bar.
- **Rolling Update Notification & Settings Controls (`internal/settings`, `main.go`, `store.svelte.ts`, `SettingsModal`, `App.svelte`)**: Checked GitHub releases against the embedded version (including prereleases while on `-beta`) with a persisted `autoCheckUpdates` preference (enabled by default), showing a pinned bottom-right toast with a clickable `View release` action, plus an `Updates` section in Settings with a `Check for updates` button and auto-check toggle.

## [0.3.2-beta] - 2026-12-01

### Added
- **Workload Scheduling & Rollout Specs (`specs.ts`, `DetailDrawer`)**: Rendered `tolerations`, `affinity`, `nodeSelector`, `topologySpreadConstraints`, `securityContext`, `hostNetwork`/`hostPID`/`hostIPC`, `schedulerName`, `runtimeClassName`, `dnsPolicy`, `terminationGracePeriodSeconds`, `imagePullSecrets`, `volumes`, `DaemonSet` rolling update fields, and `CronJob` job-template/history specs inside `Specification & status` with expand toggles.

### Changed
- **Centered Low-Contrast Loading States (`style.css`, `App.svelte`, `ResourceTable`, `DetailDrawer`, `HelmReleaseOverview`, `BottomDock`)**: Centered `Loading…` indicators horizontally and vertically across loading views and lowered contrast via muted reduced opacity.
- **Workspace & Stream Errors Moved to Toasts (`ResourceTable`, `DetailDrawer`, `ControlledPodsSection`, `LogViewer`, `TerminalView`, `BottomDock`)**: Moved inline error banners (including connection drops, `dial tcp`, and RBAC `forbidden` errors) to deduplicated bottom-right toast notifications, keeping modal validation banners inside `ApplyModal` and `PortForwardModal`.
- **Disconnected Bottom Bar Guard (`App.svelte`)**: Disabled bottom bar `Apply` and `Forwards` buttons whenever no context is active or `clusterStatus === "disconnected"`.
- **Themed Dropdown Menus (`Select.svelte`, `TopBar`, `SettingsModal`, `LogViewer`, `TerminalView`, `PortForwardModal`)**: Replaced native browser `<select>` controls with a theme-matched keyboard-accessible custom `<Select>` dropdown component using the existing light/dark theme tokens.
- **Preserved Tab Scroll & Table State (`App.svelte`, `ResourceTable`, `DetailDrawer`, `store.svelte.ts`)**: Kept main-view table state and scroll positions alive across tab switches and saved per-tab `Overview` scroll offsets and subtabs across multi-tab navigation.

### Fixed
- **Kubeconfig Unreachable-Cluster Freeze (`store.svelte.ts`, `internal/kube/manager.go`, `internal/kube/service.go`)**: Stopped locking `SettingsModal` kubeconfig controls while dialing clusters by running context connection asynchronously after reloading local kubeconfig files, and added an 8s TCP dial and metadata request timeout so unreachable clusters fail fast without aborting live watches or streams.
- **Hide Usage Bars Without Metrics Server (`internal/kube`, `ResourceTable`, `DetailDrawer`, `format.ts`, `specs.ts`)**: Detected `metrics.k8s.io/v1beta1` availability and hid container CPU/memory usage bars when unavailable, displaying configured Request/Limit or `N/A` text instead.
- **Deleted Resource Tab Notice (`DetailDrawer`)**: Detected `404` / NotFound errors when loading or refreshing a deleted resource tab, cleared stale object state, and rendered a clear deleted-resource notice with `Retry` and `Close tab` actions.
- **Node YAML Edit Optimistic Concurrency Conflicts (`internal/kube/service.go`)**: Automatically rebased non-conflicting user YAML edits onto the latest server object on HTTP `409 Conflict` (such as kubelet `Node` status heartbeats advancing `resourceVersion`) while surfacing genuine concurrent field conflicts.

## [0.3.1-beta] - 2026-11-27

### Added
- **Version Bump Script (`scripts/version`, `scripts/bump-version.sh`)**: Stored the canonical version in `scripts/version` and added `scripts/bump-version.sh` to update all frontend and desktop packaging version placeholders in one command.

### Changed
- **Author, Publisher, Maintainer & Copyright Metadata (`LICENSE`, `build/`)**: Updated author, publisher, maintainer, vendor, and copyright fields across `LICENSE` and desktop packaging metadata to `Maulana Yusuf`, and updated `frontend/.npmrc` to `min-release-age=7`.
- **Build Assets & Embedded Static Footprint (`build/`, `Taskfile.yml`, `frontend/public/`)**: Removed unused Android, iOS, Docker, and stale macOS/Linux build assets and tasks (`-57` files / ~4.2 MB), subsetted `GoogleSansFlex` to Latin `WOFF2` (`3.8 MB` → `1.1 MB`, preserving variable axes and `tabular-nums`), and resized `frontend/public/icon.png` to a 64×64 favicon (`280 KB` → `7.2 KB`).
- **Component & Backend Modularization (`DetailDrawer`, `internal/kube/helm*.go`, `internal/logs/aggregate.go`)**: Extracted `HelmReleaseOverview`, `ConfigDataTable`, and `ControlledPodsSection` out of `DetailDrawer.svelte`; split `internal/kube/helm.go` into `helm.go`, `helm_watch.go`, and `helm_render.go`; and refactored `StartWorkload` into a structured `workloadAggregator`.
- **Codebase Deduplication & Dead Code Cleanup**: Removed unused `tslib` devDependency and dead Go/TypeScript helpers (`ResourceRef.GroupVersion`, `Manager.KubeconfigFiles`, `NewManagerWithRules`, unused `api.ts` type re-exports, `--space-5`); shared Go watch flusher/backoff helpers and `slices.Contains`; and shared frontend `Icon.svelte`, `dom.ts` (`cssZoom`, `startPointerDrag` with `pointercancel` cleanup, `horizontalWheelScroll`), `isPlainObject`, and workload/owner kind sets.
- **Pod Metrics & Log Viewer Performance (`ResourceTable`, `LogViewer`, `format.ts`)**: Deduplicated CPU/memory text width measurement without full `ResourceMeter` allocations, switched `measureCache` to 2,000-entry oldest-first eviction, memoized `LogViewer` filtered entries outside scroll reactivity, and cached formatted log timestamps.
- **Expanded Unit Test Coverage (`internal/kube`, `internal/portforward`, `frontend/tests/lib.test.ts`)**: Added tests for `runWatch` `410 Gone` relisting, `portforward.resolveTarget`, and `format.ts`/`resources.ts` helpers.

### Fixed
- **Log Viewer Initial Render Reactivity (`LogViewer.svelte`)**: Tracked `version` in the `view` `$derived` alongside memoized `filtered` entries so newly streamed or reloaded logs render immediately without waiting for a scroll event when no search filter is active.
- **Helm Cluster-Scoped Reconciliation (`internal/kube/helm.go`)**: Resolved old manifest objects via `resolveObjectRef` before pruning so cluster-scoped resources (`ClusterRole`, `CRD`, etc.) are not deleted during Helm upgrades or rollbacks.
- **Helm Uninstall Error Handling (`internal/kube/helm.go`)**: Propagated manifest decode and resource delete errors (ignoring `NotFound` and missing CRD `NoMatchError`) before removing `sh.helm.release.v1` Secrets so failed uninstalls never erase release history.
- **Rapid Context Switch Hydration Race (`frontend/src/lib/store.svelte.ts`)**: Replaced the boolean `#hydrating` guard with a monotonic `#hydrateSeq` counter so switching away from a slow/offline cluster hydrates the newly selected context instead of leaving the UI blank.
- **Workload Logs `Follow: false` Termination & Reconnect (`internal/logs/aggregate.go`)**: Stopped `watchLoop` after the initial list when `Follow` is disabled so streams emit `Ended: true` cleanly, and automatically reconnected dropped or restarted container streams when `Follow` is enabled.
- **Helm Tracker Memory Retention (`internal/kube/helm.go`)**: Stored lightweight `helmSummary` table rows indexed by release in `helmTracker` instead of retaining full decoded charts, templates, and manifests in RAM across all revisions.

## [0.3.0-beta] - 2026-11-26

### Added
- **Multi-Page Object Tabs (`TopBar`, `DetailDrawer`, `RowContextMenu`, `store.svelte.ts`, `tabs.ts`)**: Added `View in new tab` at the top of the row right-click menu opening `DetailDrawer` in full-page mode inside a `BottomDock`-style scrollable tab strip between `Namespace` and the top bar action buttons, labeling tabs as `<Kind>/<name>` with ellipsis truncation, deduplicating repeated opens, adding a red close-all `✕` button next to navigation controls when tabs are open, and redirecting `Jump to Owner` to matching already-open owner tabs.
- **Top Bar History Navigation (`TopBar`, `store.svelte.ts`, `nav.ts`)**: Added `←` / `→` Back and Forward navigation buttons in `TopBar` stepping through visited resource types and opened objects (excluding namespace changes and drawer closes, disabled when at history bounds).
- **Row Context Menu & Scale Modal (`ResourceTable`, `App.svelte`, `store.svelte.ts`)**: Added themed right-click action menus on resource rows with icons matching `DetailDrawer` (`Jump to Owner`, `Port forward`, `Scale`, `Restart`, `View logs`, `Exec shell`, `Edit YAML`/`Edit values`, `Delete`/`Uninstall`), plus a centered `Scale` modal supporting arrow keys and `Enter` to apply.
- **Log Timezone Setting (`settings`, `SettingsModal`, `LogViewer`)**: Added a persistent `Timezone` selector (`local` default, `UTC`, and IANA zones) converting Kubernetes log timestamps to `YYYY-MM-DD HH:mm:ss`.

### Changed
- **Controlled Pods Context Menu (`DetailDrawer`, `RowContextMenu`)**: Added right-click Pod actions matching `ResourceTable` (`Jump to Owner`, `Port forward`, `View logs`, `Exec shell`, `Edit YAML`, `Delete`) via a shared `RowContextMenu` component.
- **Context Selector in Settings (`SettingsModal`, `Sidebar`)**: Moved the cluster `Context` dropdown from `Sidebar` to the top of the `Kubeconfig` section in `Settings`.
- **Top Bar Order & Borderless Select Carets (`TopBar`, `style.css`)**: Placed `Namespace` on the left and grouped `[←] [→] [Refresh] [Theme] [Settings]` on the right of `TopBar`, and hid native `<select>` dropdown arrows globally (`appearance: none`).
- **Controlled Pods Selection & Clean Row Highlight (`DetailDrawer`, `ResourceTable`)**: Made controlled `Pods` table cells non-selectable matching the main table, and removed the left blue border line on focused rows (using clean `var(--selected)` row highlight).
- **Controlled Pods Focus & Table Actions (`DetailDrawer`)**: Switched controlled `Pods` rows to single-click highlight and double-click open (keeping Pod names plain monospace text), and removed row `Logs`/`Shell` action buttons.
- **Bar Reorganization (`TopBar`, `App.svelte`)**: Removed the app icon from `TopBar`, moved the cluster status dot and Kubernetes version chip to the left of the bottom status bar, and moved `Apply` and `Forwards` to the right of the bottom status bar before `Dock`.
- **Sidebar Context & Minimal Top Bar (`Sidebar`, `TopBar`)**: Moved the `Context` selector with a compact `Context` heading to the top of `Sidebar`, and removed the redundant `Namespace` label in `TopBar` leaving the dropdown alone.
- **Plain Controlled Pod Names & Port-Forward Icon (`DetailDrawer`, `ResourceTable`)**: Styled controlled Pod name buttons cleanly (`var(--text-strong)`, monospace, no blue color or hover underline) matching the main table, and updated the context menu `Port forward` icon to a box-with-arrow `forward` icon.
- **Double-Click `DetailDrawer` Toggle & Single-Click Focus (`ResourceTable`)**: Single-clicking a row highlights it as focused/active while double-clicking toggles `DetailDrawer`.
- **Disable Pinch/Browser Zoom (`index.html`, `style.css`, `App.svelte`)**: Blocked trackpad pinch-to-zoom (`wheel` with `ctrlKey`/`metaKey`, `gesturestart`/`gesturechange`, `touch-action: pan-x pan-y`) and keyboard zoom shortcuts so viewport zoom stays controlled cleanly via `Settings -> Screen scale`.
- **Undraggable App Logo (`TopBar`)**: Marked the top bar `/icon.png` logo non-draggable (`draggable="false"`, `-webkit-user-drag: none`, `user-select: none`).
- **Port Forward Remote Port Input (`PortForwardModal`)**: Showed only the discovered ports dropdown when container/service ports exist, falling back to the numeric input only when no ports are declared (`ports.length === 0`).

### Fixed
- **Deletion Confirmation Grammar (`store.svelte.ts`)**: Fixed `"deleteed"` typo in delete confirmation dialogs and toast messages (`"deleted"` / `"uninstalled"`).

## [0.2.1-beta] - 2026-11-26

### Added
- **CRD Structured Spec Rendering (`specs.ts`, `DetailDrawer`)**: Replaced generic `(N) item(s)` fallbacks with bounded structured `Specification & status` rendering for Cilium and other CRDs (flattening nested fields, summarizing object arrays and Envoy `@type` resources, summarizing `CustomResourceDefinition` without dumping `openAPIV3Schema`, rendering labeled selector `.chips` rows, and capping long lists at 5 items with an inline expand toggle).
- **Aggregated Workload Logs (`logs.StartWorkload`, `LogViewer`, `DetailDrawer`)**: Added an aggregated `Logs` button in `DetailDrawer` for workloads (`Deployment`, `ReplicaSet`, `StatefulSet`, `DaemonSet`, `Job`, `CronJob`) streaming all main containers with a 15-pod safety cap, evenly split `TailLines`, automatic live following of newly created rollout Pods without reconnecting, and uniquely colored Pod name prefixes before each log line.
- **Controlled Pods `Logs` & `Shell` Buttons (`DetailDrawer`)**: Added compact `Logs` and `Shell` text action buttons between `Name` and `Ready` on each row in `DetailDrawer`'s controlled `Pods` table.
- **Log Viewer `Wrap` Toggle (`LogViewer`)**: Added a `Wrap` checkbox to toggle between single-line horizontal scrolling (`white-space: pre`) and word-wrapped lines (`white-space: pre-wrap; word-break: break-all`).

### Changed
- **Status Toasts & Connectivity Notifications (`App.svelte`, `store.svelte.ts`, `format.ts`)**: Replaced global top connectivity error banners with bottom-right status toasts (`info` blue, `ok` green, `warn` yellow, `error` red) featuring filled status icons, ease-in-out fade transitions, word-count-scaled conditional timeouts (`toastTimeoutMs`) that pause on hover/focus, wrapping for long unformatted messages without overflow, underlined `Copy` links on `warn`/`error` toasts, and a pinned connectivity toast with `Retry` until reconnected or dismissed (keeping inline modal/panel `.banner.error` blocks unchanged).
- **Sibling CRD Spec Module (`crdSpecs.ts`, `specs.ts`)**: Split CRD spec flattening, acronym humanization, `CustomResourceDefinition` summary, and `buildSelectorGroups` out of `specs.ts` into `frontend/src/lib/crdSpecs.ts`.
- **Controlled Pods Layout & Drawer Width (`DetailDrawer`)**: Moved the `Logs` / `Shell` action column (empty header) between `Name` and `Ready`, increased button gap (`8px`) and column gutters (`16px`) with middle alignment and `Restarts` flush-right, and widened default `DetailDrawer` width from `40vw` to `45vw`.

### Fixed
- **YAML Edits Preserving Attribute Deletions (`internal/kube/service.go`, `DetailDrawer`)**: Switched `Service.Update` from Server-Side Apply to full replacement (`PUT`, matching `kubectl edit`) with `metadata.resourceVersion` preserved (`PrepareForUpdate`), and ensured **Edit** loads full raw YAML instead of neated YAML so deleting foreign-owned fields (e.g., terminating PV `finalizers`, Node `node-role` labels) takes effect.
- **Auto-Reload After Reconnect (`store.svelte.ts`, `ResourceTable`, `DetailDrawer`, `watch.go`)**: Automatically hydrated `APIResources`, `Namespaces`, and active watches in `#probeCluster()` when recovering from an offline startup or disconnect (`reconnectNonce`), and lowered max watch backoff to `10s`.
- **Log Filter Box Overflow (`LogViewer`, `BottomDock`)**: Added `min-width: 0` across `.dock`, `.body`, `.logs`, `.bar`, and `.out` (with `overflow: hidden` on `.logs`) so long unwrapped log lines scroll horizontally inside `.out` instead of pushing the `Filter lines…` box off-screen.
- **CRD Label Formatting & Policy Rule Rendering (`specs.ts`)**: Preserved plural acronyms (`Destination CIDRs`, `External IPs`, `Load balancer IPs`, `Allow first last IPs`) and `BootID` on `CiliumNode`, labeled IP pool `blocks` as `CIDR Blocks`, unpacked `CiliumClusterwideNetworkPolicy`/`CiliumNetworkPolicy` `specs[]` rule lists cleanly, and raised summary depth/key limits so nested `ingress`/`egress` rules and ports render completely.
- **Log Viewer Scroll & Virtualization (`LogViewer`, `logWindow.ts`)**: Replaced fixed `16px` virtualizer math for wrapped lines with per-row height estimation/DOM measurement and viewport scroll anchoring (`computeLogWindow`), guarded `stickBottom` against async batch bursts and `onWheel` upward scrolling, and preserved scroll position when `MAX_LINES` trims or `Wrap` toggles.
- **Helm Template Sprig & Capabilities Support (`internal/kube/helm.go`)**: Switched Helm template functions to `github.com/Masterminds/sprig/v3` (fixing missing `semver` and related Sprig functions on charts like Cilium), added `.Capabilities.APIVersions.Has`, `fromYamlArray`/`fromJsonArray`, and wired live cluster `lookup`.
- **Resource Table Header Overlap (`ResourceTable.svelte`)**: Raised sticky `thead th` `z-index` above `.meter-req-mark` so scrolling Pod rows no longer float vertical request lines over column headers.
- **Pod Usage Text Cropping & Bar Alignment (`format.ts`, `ResourceTable.svelte`)**: Fixed `measureTextWidth(..., true)` applying `font-variant-numeric: tabular-nums` after `style.font` (which otherwise reset `tabular-nums`) and normalizing by CSS `zoom`, plus kept `.cell-meter` locked to `var(--text-w)` so trailing units (`173m`, `815Mi`) are never cropped and all usage bars stay aligned across rows.
- **Resource Meter Fill Clipping**: Added an inner rounded `.meter-clip` container inside `.meter-track` (`style.css`, `ResourceTable.svelte`, `DetailDrawer.svelte`) so low-percentage usage fills render as a partial circle clipped to the pill track instead of a flat vertical line while keeping `.meter-req-mark` extending 2px above and below the bar.

## [0.2.0-beta] - 2026-11-21

### Added
- **Helm Release Support (`internal/kube/helm.go`, `DetailDrawer`, `Sidebar`)**:
  - Added a `Helm` (`Release`) menu section placed right after `Cluster` in the sidebar, streaming live deduplicated latest-revision releases (`Name`, `Revision`, `Status`, `Chart`, `App Version`, `Age`) from in-cluster `sh.helm.release.v1` Secrets without adding external Helm SDK dependencies.
  - Added `DetailDrawer` support for Helm releases with `Overview` (release metadata, chart/app versions, deployment timestamps, notes, and a paginated 5-row `Revisions` history table with one-click **Rollback**), `Values` (`User values` checkbox toggle matching the `Neat` YAML toggle—unchecked shows merged values, checked shows user-only values—plus live YAML editing & **Apply** to re-render templates and upgrade the release to revision `v<N+1>`), `Manifest` (syntax-highlighted rendered Kubernetes manifest), and **Uninstall** (deleting managed resources and release history).
- **Zero-Dependency YAML Syntax Highlighting (`YamlEditor`, `yamlHighlight.ts`)**: Added lightweight YAML syntax highlighting for read-only viewing and live overlay editing in both `DetailDrawer` and `ApplyModal`, with matching Dark and Light theme tokens in `frontend/public/style.css`.
- **Controlled Pods List in `DetailDrawer`**: Added a live-watching, paginated (`5` rows per page) `Pods` summary table (`Name`, `Ready`, `Status`, `Age`, `Restarts`, click a row to inspect that Pod) above `Events` for workload controllers (`Deployment` tracking both old and new `ReplicaSet`s during rollouts until old `ReplicaSet` pods terminate, `ReplicaSet`, `StatefulSet`, `DaemonSet`, `Job`, `CronJob`), `Service` (via `spec.selector`), `Node` (via `spec.nodeName` field selector), and `Namespace` (Pods in that namespace).
- **Filtered Table Watches, Immutable Edit Guard & Owner UID (`internal/kube`)**: Added `Service.WatchFiltered` (`labelSelector` / `fieldSelector` query support), `Service.Update` (blocking changes to immutable identity fields `kind`, `apiVersion` group, `metadata.name`, and `metadata.namespace` when editing from `DetailDrawer`), and `OwnerRef.UID` on `Row` metadata.

### Changed
- **Lazy-Loaded Terminal Bundle (`BottomDock`)**: Dynamically imported `TerminalView` (`@xterm/xterm`) when opening a container shell tab, splitting it out of the main JS chunk to keep initial startup bundle well under Vite's 500 kB limit.
- **Resource Meter & Drawer Layout**: Set the Pod table's CPU/Memory usage text-to-bar gap to `8px` (`--space-2`) starting from the exact longest usage text width, extended the vertical request marker line 2px above and 2px below all usage bars (`z-index: 2`, removing track clipping), and initialized `DetailDrawer` width to 40% of the app viewport width when opened.
- **Unready Workload Highlighting**: Highlighted unready workload rows in yellow (`--warn`) while leaving `0/0` scaled-to-zero and `Complete`/`Completed`/`Succeeded` workloads normal and highlighting unready error states (`Name` + `Ready` for `Pod`, `Deployment`, `StatefulSet`; `Name` for `ReplicaSet`, `DaemonSet`; `Name` + `Completions` for `Job`; `Ready` only inside `DetailDrawer`'s `Pods` table).
- **CI Workflow Actions & Release Flag (`.github/workflows/ci.yml`)**: Updated GitHub Actions steps (`checkout@v6`, `setup-go@v6`, `setup-node@v6`, `upload-artifact@v7`, `download-artifact@v8`) to Node 24 majors and passed `--latest` on `gh release create`.

### Fixed
- **DetailDrawer Reload Guard**: Scoped `DetailDrawer`'s selection reload `$effect` with an explicit context/resource/namespace/name key and `untrack` so unrelated UI state toggles (such as toggling the bottom dock) cannot clear the loaded object or flash `Loading…`.

## [0.1.3-beta] - 2026-11-19

### Added
- **GitHub Actions CI & Auto-Release (`.github/workflows/ci.yml`)**: Added automated validation/testing on PRs and pushes to `master`, plus 4-target release builds (`linux/amd64`, `windows/amd64`, `darwin/arm64`, `darwin/amd64`) with combined `SHA256SUMS` when `build/config.yml` `info.version` is bumped.
- **Dock Tab Icons, Status Colors & Close All**:
  - Replaced text badges in `BottomDock` tabs with Logs and Shell SVG icons colored by live session status (`green` = connected, `yellow` = connecting/reconnecting, `red` = disconnected via `connected` events on `logs.Event` and `exec.Event`).
  - Made the dock tab strip horizontally scrollable when many tabs are open (with hidden scrollbar and overflow mouse-wheel scrolling) and added a **Close all** button (with confirmation prompt) next to the hide dock button.
- **Minimalist Scrollbars**: Added lightweight `6px` custom scrollbars across the app while hiding the scrollbar on the `BottomDock` tab strip.
- **ConfigMap & Secret Data Viewer in DetailDrawer**:
  - Added a borderless paired `Data` table for `ConfigMap` and `Secret` resources showing keys and values side by side, truncating values longer than 100 characters with expand/collapse toggles and placing copy buttons before each value.
  - Masked `Secret` keys after the first 4 characters (`****` for `<= 4` chars) with an eye toggle before each key, and masked `Secret` values with a constant 20-asterisk placeholder alongside eye and copy buttons before each value (base64-decoding UTF-8 text on reveal and copy, with base64 fallback for binary data).
- **Log Text Selection & High-Contrast Timestamps**: Made container log text in `LogViewer` selectable while coloring Kubernetes timestamps in high contrast (`--accent`) and keeping timestamps non-selectable.
- **Service Cluster FQDN in DetailDrawer**: Added a copyable `Cluster FQDN` (`<name>.<namespace>`) on the last line of `Service` `Specification & status` and removed the copy button from `Ports`.
- **Unified Build, Test & Checksum Script (`scripts/build.sh`)**: Added `scripts/build.sh` to validate and test frontend/Go, build OS/arch-named release binaries into `bin/dist/`, and generate/verify deterministic `SHA256SUMS` (supporting `--test-only`, `--skip-tests`, and `--checksums-only` modes for GitHub Actions).

### Changed
- **DetailDrawer Spec Mapper Extraction**: Extracted pure resource spec, selector, and container summary builders out of `DetailDrawer.svelte` into `frontend/src/lib/specs.ts`.
- **LogViewer Windowing & Pre-Split Ingest**: Pre-parsed Kubernetes log timestamps and search text once on ingest and windowed `.out` rendering so 10,000-line buffers avoid per-batch array cloning and DOM bloat.
- **Pod Meter Text Width Caching**: Added bounded memoization (with font-load invalidation) to `measureTextWidth` in `frontend/src/lib/format.ts`.
- **Backend & Store Cleanup**: Removed unused Wails bindings (`GetYAML`, `ObjectEvents`, `Service.KubeconfigFiles`), unused `ShowWide` setting, unused `stream.Registry.Len`, dead branches in `internal/kube/neat.go`, and `internal/kube/aliases.go`; limited `GetDetail` workload metrics lookups to workload kinds and deduplicated `AppState.reload()` via `reloadContexts()`.
- **Unit Test Coverage**: Added unit tests for `internal/exec`, `internal/stream` (`Stop`/`StopAll`), and frontend `format.ts`/`specs.ts` (`npm test` via `node --test`).
- **Bottom-Right Dock Button**: Moved the **Dock** toggle button out of `TopBar` into a bottom bar anchored at the bottom-right corner.
- **YAML Edit Escape Behavior**: Pressing `Esc` (or clicking `Cancel`) while editing YAML in `DetailDrawer` now discards edits without a confirmation prompt and exits edit mode without closing the drawer.

### Fixed
- **LogViewer Empty Output Regression**: Combined `LogViewer` filtering and windowing into a single `view` `$derived.by` tracking `version` so in-place log ingestion always updates the UI when no search filter is active.
- **Dock Tab Error Status**: Marked dock tabs as `disconnected` when `Kube.PodContainers` fails in `LogViewer` or `TerminalView` instead of leaving them stuck on `connecting`.
- **Stream Registry Reused-ID Race**: Returned a per-stream `done` callback from `stream.Registry.Start` so an exiting stream cannot remove or cancel a newer stream registered under the same ID.
- **Kubeconfig Reset Cache Race**: Added a generation counter in `kube.Manager` so in-flight `For` client builds cannot cache stale clients after `Reset` or `SetKubeconfigPaths`.
- **Manifest `List` Validation**: Applied `apiVersion`, `kind`, and `metadata.name` checks to every item expanded from `kind: List` manifests in `DecodeManifest`.
- **Settings Save Ordering**: Serialized and coalesced `Settings.Save` calls in `AppState` so rapid UI preference changes cannot overwrite newer state out of order.
- **Table Watch `resourceVersion` Handling**: Preserved the outer `Table` list `resourceVersion` in `parseTable` (falling back to row `resourceVersion` only on watch events where outer RV is empty) to avoid immediate `410 Gone` relists.
- **Port Forward Dual-Protocol Crash**: Keyed `PortForwardModal` port options by port/protocol/name/index (preventing Svelte duplicate-key crashes on Services like `kube-dns` exposing `53/TCP` and `53/UDP`) and guarded port lookups against stale async updates.
- **DetailDrawer Stale Load & Scale Reset**: Added request sequencing in `DetailDrawer.load()` so slow responses from a previously selected resource cannot overwrite the current selection, and reset inline `replicas` scale input when switching resources.
- **Log Streaming Lines Over 1 MiB**: Replaced `bufio.Scanner` with a chunked `bufio.Reader` loop in `logs.Pump` so log lines exceeding 1 MiB split cleanly instead of aborting the stream with `bufio.ErrTooLong`.
- **Dock Logs & Shell Reconnect Loop**: Kept dock tab connection statuses in a separate `dockStatuses` map outside `app.dock` tab objects so status transitions no longer replace keyed tab items and restart `LogViewer` / `TerminalView` streams.
- **DetailDrawer Container Image Truncation**: Truncated long container image names/tags with ellipsis so they no longer expand `DetailDrawer` width or cause horizontal scrolling.

## [0.1.2-beta] - 2026-11-19

### Added
- **Neat YAML Mode & YAML Copy in DetailDrawer**:
  - Added `ObjectToNeatYAML` / `NeatObject` in `internal/kube` and `neatYaml` on `ObjectDetail` to strip server-managed state, runtime fields, and defaulted Kubernetes values (`status`, `managedFields`, `uid`, `resourceVersion`, `creationTimestamp`, `last-applied-configuration`, auto-mounted service account token volumes, and Pod/Service/Deployment defaults).
  - Added a session-scoped **Neat** checkbox (default off) and a **Copy** button in the `DetailDrawer` YAML toolbar (copies neated YAML when Neat is enabled, or raw YAML otherwise).
- **Quick Copy Buttons & Expandable Long Values**:
  - Added inline copy icon buttons on the left of key `Metadata`, `Specification & status`, and container image values in `DetailDrawer`.
  - Truncated label and annotation values longer than 100 characters with a clickable ellipsis (`…`) to expand and collapse inline.
- **Resizable & Abbreviated Resource Sidebar**:
  - Abbreviated well-known long resource kinds in the sidebar (`CRD`, `PVC`, `PDB`, `HPA`, `VPA`, `CSR`).
  - Made the resource sidebar horizontally resizable via its right border up to the width required to display the longest resource name in full.

### Changed
- **Release Guide**: Added [RELEASE.md](RELEASE.md) documenting all application version placeholders and step-by-step release instructions.
- **Text Selection Rules**: Disabled text selection globally across the UI while keeping inputs, textareas, and `DetailDrawer` value fields (plus both keys and values on Labels, Annotations, and Selectors) selectable.
- **Container Resource Usage Boxes in DetailDrawer**: Wrapped each container's CPU and memory meters in a center-aligned outlined container matching the drawer background (`--border` outline) with the metric name and usage text placed side-by-side underneath the progress bar for consistent alignment across multi-container pods.
- **Release Metadata**: Bumped application version placeholders and release tag to `v0.1.2-beta` (`v0.1.2 (beta)` in Settings).

### Fixed
- **Pod Table Usage Text Overlap**: Re-measures rendered Google Sans Flex usage text widths in pixels once fonts load (with character-width floor and a `2px` bar gap) so values such as `250m` never overlap the adjacent CPU/Memory usage progress bar.

## [0.1.1-beta] - 2026-11-17

### Added
- **Cluster Connection Health Indicator & Version Tag**:
  - Added connection status dot beside the cluster version pill in `TopBar` (`green` when connected, `yellow` when not replying for 5s, `red` when timed out for 30s or disconnected).
  - Added application version pill (`v0.1.1 (beta)`) in the `SettingsModal` header.
- **Persistent Dock Sessions & Tab Redirect**:
  - Minimizing and reopening `BottomDock` now keeps active container shell and log sessions alive until their tab is explicitly closed.
  - Clicking `Logs` or `Shell` for a pod/container that already has an open dock tab now focuses and un-minimizes the existing tab instead of opening duplicates.
- **Sidebar Accordion Ordering, Default Collapse & CRD Separator**:
  - Ordered native sidebar sections as `Cluster`, `Workloads`, `Network`, `Storage`, `Config`, and `Access`, with only the first 5 expanded by default and all other groups collapsed by default.
  - Added a `CRDs` divider separating built-in Kubernetes resource groups from custom resource definition groups (`HTTPRoute` and `Gateway` moved out of hardcoded `Network` into dynamic CRD groups).
- **Object Overview & Events in DetailDrawer**:
  - Added **Overview** and **YAML** tabs when inspecting a selected resource (`GetDetail` and `ObjectEvents` on `kube.Service`).
  - Displays structured **Metadata** (name, namespace, API version/kind, creation age & timestamp, UID, resourceVersion/generation, ownerReferences, finalizers, labels, and annotations), resource-specific **Specification & status** summaries, **Containers**, **Conditions**, and related Kubernetes **Events**.
- **Container Resource Usage Progress Bars**:
  - Fetches live container CPU (`m`) and memory (`bytes`) usage via `metrics.k8s.io/v1beta1` for Pods and workload controllers (`GetDetail`, `PodMetrics`).
  - Added **CPU Usage** and **Memory Usage** columns to the Pod table (placed right after the `Status` column) with uniform track widths across rows, and side-by-side CPU/Memory meters in `DetailDrawer`, using a `10px` bar height (`--meter-h`).
  - Renders rounded-edge progress bars on a theme-matched grey track representing resource limits, with a vertical line marker for resource requests (white at `request / limit` when both request and limit are defined, or yellow at `25%` when only a request is defined so `100%` equals `4 × request`).
  - Falls back to plain-text usage (`N/A` when metrics are unavailable) when neither request nor limit is defined, omits the vertical marker when only a limit is defined, colors the bar indicator by usage threshold (`<80%` green, `80%–94.99%` yellow, `>=95%` red), and shows `Used / Request / Limit` on hover.
- **Jump to Owner Navigation**:
  - Added **Jump to Owner** button in `DetailDrawer` for owned objects (`Pod`, `ReplicaSet`, `Job`, etc.), navigating directly to the controlling owner resource and disabling the button when no owner reference exists (such as standalone pods).
- **DetailDrawer Action Icons & Search Clear Buttons**:
  - Replaced `DetailDrawer` header action buttons (`Logs`, `Shell`, `Refresh`, `Edit YAML`, `Delete`) with right-aligned icon buttons (keeping text buttons for `Overview`/`YAML`, `Jump to Owner`, `Port forward`, and per-container `Logs`/`Shell` actions).
  - Removed the redundant right-hand action column from the Pod table since all actions are available in `DetailDrawer`.
  - Added clear (`✕`) buttons to the sidebar resource search bar and table filter input when non-empty.
  - Set resource usage meter text to use Google Sans Flex (`--sans`) with tabular numerals.
- **Persistent Column Order & Widths**:
  - Custom column orders (`columnOrders`) and resized column widths (`columnWidths`) are now persisted per resource type in `settings.json` across restarts.
- **Row Selection Toggle**:
  - Clicking an already-selected object row in `ResourceTable` now toggles `DetailDrawer` closed.
- **Settings Modal (`SettingsModal.svelte`)**:
  - Added **Screen scale** selector (`50%`, `75%`, `100%`, `125%`, `150%`, default `100%`).
  - Added removable **Kubeconfig** file and folder list (defaulting to `$HOME/.kube/config` on Linux/macOS and `%USERPROFILE%\.kube\config` on Windows) with `~` and environment variable expansion, non-recursive folder scanning for valid kubeconfigs, native file/folder picker dialogs, and a **Reset to default** action.
- **Interactive Resource Table Columns**:
  - Made table columns static (`table-layout: fixed` with explicit `<col>` widths), resizable via header edge handles (double-click to reset), and draggable to reorder columns per resource type.
  - Long resource names and cell values no longer wrap and are clipped cleanly at the next column boundary.
- **Typography & Spacing System**:
  - Bundled the **Google Sans Flex** variable font (`frontend/public/fonts/GoogleSansFlex.ttf`, SIL OFL 1.1) for offline desktop use.
  - Standardized UI layout and component spacing on an 8-point grid (`--space-1`..`--space-6`).

### Changed
- **Wide Resource Columns by Default**: `ResourceTable` now displays all Kubernetes table columns (`kubectl get <resource> -o wide` equivalent) by default and removes the `Wide` toolbar checkbox.
- **DetailDrawer Ledger Layout**: Redesigned `DetailDrawer` sections and `Events` into flat horizontal ruled sections and a structured tabular ledger (`Reason`, `Message`, `Age`) without nested cards or decorative left-border stripes.
- **TopBar Controls & Branding**:
  - Removed the `wailsail` text label from the TopBar while keeping the app icon.
  - Removed the `+` prefix from the `Apply` button and changed the `Reload` button to an SVG refresh icon.
  - Replaced the text theme toggle with SVG icons (System monitor, Light sun, Dark moon) and added a Settings gear icon button.
- **Hover Tooltips**: Removed hover `title` tooltips from non-interactive elements (table cells, column headers, pills, chips, and static text) and added descriptive action tooltips to clickable buttons (and container resource usage progress bars).

### Fixed
- **Sub-100% Screen Scaling**: Fixed `50%` and `75%` screen scale options by applying CSS `zoom` with a fixed-inset root container where Wails v3's native `Window.SetZoom` clamps values below `1.0`.
- **Reload Preserves Current Page**: Clicking `Reload` in the TopBar (or updating kubeconfig paths) now keeps the currently viewed resource type and open selection instead of resetting to the `Pod` page.
- **App Icon Transparency**: Synced the transparent root `icon.png` across `frontend/public/icon.png`, `build/appicon.png`, `build/ios/icon.png`, and platform icon bundles.

## [0.1.0] - 2026-11-16

### Added
- Initial release of **`wailsail`** built with Go, Wails v3, and Svelte 5 + TypeScript.
- Kubernetes context & namespace switching, dynamic API resource discovery, and live table watches (`meta.k8s.io/v1` `Table` with 150ms batching).
- Server-Side Apply (`fieldManager: "wailsail"`), resource deletion, scaling, and rollout restarts.
- Container log streaming (`wailsail:logs:<id>`) and interactive container shell via WebSocket/SPDY (`wailsail:exec:<id>`) in the bottom dock.
- Local TCP port forwarding for Pods and Services (`wailsail:portforwards`).
- Atomic user settings persistence at `<UserConfigDir>/wailsail/settings.json`.
