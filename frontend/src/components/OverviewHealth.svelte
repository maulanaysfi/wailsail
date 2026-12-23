<script lang="ts">
  import { untrack } from "svelte";
  import { Kube, errorMessage, type ClusterHealthResult, type OverviewEvent } from "../lib/api";
  import { age } from "../lib/format";
  import { app } from "../lib/store.svelte";
  import Select from "./Select.svelte";
  import MorphLoader from "./MorphLoader.svelte";

  let hours = $state(7);
  let data = $state<ClusterHealthResult | null>(null);
  let loading = $state(true);
  let expandedMsgs = $state<Record<string, boolean>>({});
  let truncatedMsgs = $state<Record<string, boolean>>({});
  let loadSeq = 0;
  let lastErr = "";

  const hourOptions = [
    { value: 1, label: "1h" },
    { value: 7, label: "7h" },
    { value: 24, label: "24h" },
  ];

  async function fetchHealth(showLoading = false) {
    const ctx = app.context;
    if (!ctx) return;
    const h = hours;
    const seq = ++loadSeq;
    if (showLoading) loading = true;
    try {
      const res = await Kube.ClusterHealth(ctx, h);
      if (seq !== loadSeq || app.context !== ctx) return;
      data = res;
      lastErr = "";
    } catch (e) {
      if (seq !== loadSeq || app.context !== ctx) return;
      const msg = errorMessage(e);
      if (msg && msg !== lastErr) {
        lastErr = msg;
        app.toast(msg, "error", { key: `overview-health:${ctx}` });
      }
    } finally {
      if (seq === loadSeq) loading = false;
    }
  }

  $effect(() => {
    const ctx = app.context;
    hours;
    app.reconnectNonce;
    if (!ctx) {
      data = null;
      loading = false;
      return;
    }
    const isInitial = untrack(() => !data);
    void fetchHealth(isInitial);
    const timer = setInterval(() => void fetchHealth(false), 10000);
    return () => {
      loadSeq++;
      clearInterval(timer);
    };
  });

  function cardPct(healthy: number, total: number): number {
    if (total <= 0) return 0;
    return Math.max(0, Math.min(100, Math.round((healthy / total) * 100)));
  }

  function eventKey(ev: OverviewEvent): string {
    return `${ev.kind}:${ev.namespace}:${ev.name}:${ev.reason}:${ev.lastSeen}`;
  }

  function eventTargetJump(ev: OverviewEvent) {
    void app.jumpToResourceIfExists({ kind: ev.kind, name: ev.name }, ev.namespace);
  }

  function toggleMsg(key: string) {
    expandedMsgs = { ...expandedMsgs, [key]: !expandedMsgs[key] };
  }

  function detectClamp(el: HTMLElement, key: string) {
    let curKey = key;
    const measure = () => {
      if (expandedMsgs[curKey]) return;
      const isOver = el.scrollHeight > el.clientHeight + 1;
      if (!!truncatedMsgs[curKey] !== isOver) {
        truncatedMsgs = { ...truncatedMsgs, [curKey]: isOver };
      }
    };
    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(measure) : null;
    ro?.observe(el);
    requestAnimationFrame(measure);
    return {
      update(nextKey: string) {
        curKey = nextKey;
        requestAnimationFrame(measure);
      },
      destroy() {
        ro?.disconnect();
      },
    };
  }
</script>

<section class="overview-page">
  {#if loading && !data}
    <MorphLoader label="Loading cluster health…" />
  {:else if data}
    {#if (data.cards?.length ?? 0) === 0}
      <p class="muted empty-cards">No resources found in cluster.</p>
    {:else}
      <div class="health-grid">
        {#each data.cards ?? [] as card (card.id)}
          {@const okPct = cardPct(card.healthy, card.total)}
          {@const badPct = Math.max(0, 100 - okPct)}
          <button
            type="button"
            class="health-card"
            onclick={() => app.selectKind(card.targetKind)}
            title={`Open ${card.title}`}
          >
            <div class="card-head">
              <div class="card-titles">
                {#if card.subtitle}
                  <span class="card-sub">{card.subtitle}</span>
                {/if}
                <span class="card-title">{card.title}</span>
              </div>
              <svg class="chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <polyline points="9 18 15 12 9 6" />
              </svg>
            </div>
            <div class="hbar-track">
              {#if okPct > 0}
                <div class="hbar-fill tone-bg-ok" style={`width:${okPct}%`}></div>
              {/if}
              {#if badPct > 0}
                <div
                  class={`hbar-fill ${card.healthy === 0 ? "tone-bg-bad" : "tone-bg-warn"}`}
                  style={`width:${badPct}%`}
                ></div>
              {/if}
            </div>
            <div class="card-metric">
              <span class="metric-num">{card.healthy} / {card.total}</span>
              <span class="metric-verb">{card.verb}</span>
            </div>
            <div class="card-note">
              <span class={`status-dot dot-${card.tone}`}></span>
              <span>{card.note}</span>
            </div>
          </button>
        {/each}
      </div>
    {/if}

    <section class="panel-box events-panel">
      <div class="events-head">
        <h3>Recent events</h3>
        <Select
          class="hours-select"
          ariaLabel="Recent events window"
          bind:value={hours}
          options={hourOptions}
        />
      </div>
      {#if (data.events?.length ?? 0) === 0}
        <div class="events-empty">
          <span class="status-dot dot-ok"></span>
          <span>No warnings or restarts in last {data.hours}h.</span>
        </div>
      {:else}
        <div class="events-wrap">
          <table class="events-table">
            <thead>
              <tr>
                <th>Reason</th>
                <th>Object</th>
                <th>Message</th>
                <th class="col-count">Count</th>
                <th class="col-age">Age</th>
              </tr>
            </thead>
            <tbody>
              {#each data.events as ev, i (`${ev.kind}:${ev.namespace}:${ev.name}:${ev.reason}:${ev.lastSeen}:${i}`)}
                {@const eKey = `${eventKey(ev)}:${i}`}
                {@const isExpanded = !!expandedMsgs[eKey]}
                {@const canToggle = !!truncatedMsgs[eKey] || isExpanded}
                <tr>
                  <td class={`col-reason tone-${ev.tone}`}>{ev.reason}</td>
                  <td class="col-obj">
                    <button
                      type="button"
                      class="obj-link"
                      onclick={() => eventTargetJump(ev)}
                      title={`Inspect ${ev.kind} ${ev.name}`}
                    >
                      {ev.kind}/{ev.name}
                    </button>
                    {#if ev.namespace}<span class="muted ns-tag">{ev.namespace}</span>{/if}
                  </td>
                  <td class="col-msg">
                    <div class="msg-wrap">
                      <span
                        class="msg-text"
                        class:clamped={!isExpanded}
                        use:detectClamp={eKey}
                      >{ev.message}</span>
                      {#if canToggle}
                        <button
                          type="button"
                          class="msg-toggle"
                          class:active={isExpanded}
                          aria-expanded={isExpanded}
                          aria-label={isExpanded ? "Collapse message" : "Expand message"}
                          title={isExpanded ? "Collapse message" : "Expand message"}
                          onclick={() => toggleMsg(eKey)}
                        >…</button>
                      {/if}
                    </div>
                  </td>
                  <td class="col-count mono">{ev.count}</td>
                  <td class="col-age mono muted">{ev.lastSeen ? age(ev.lastSeen, app.now) : "—"}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>
  {/if}
</section>

<style>
  .overview-page {
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow-y: auto;
    padding: var(--space-3);
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    background: var(--bg);
  }
  .health-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(216px, 1fr));
    gap: var(--space-3);
  }
  .health-card {
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: var(--space-2);
    padding: var(--space-3);
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    text-align: left;
    min-width: 0;
    min-height: 0;
  }
  .health-card:hover {
    background: var(--hover);
    border-color: var(--muted);
  }
  .health-card:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 1px;
  }
  .card-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: var(--space-2);
    min-height: 32px;
  }
  .card-titles {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .card-sub {
    font-size: 11px;
    line-height: 14px;
    color: var(--muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .card-title {
    font-size: 15px;
    line-height: 20px;
    font-weight: 500;
    color: var(--text-strong);
  }
  .chev {
    width: 14px;
    height: 14px;
    color: var(--muted);
    flex-shrink: 0;
    margin-top: 2px;
  }
  .health-card:hover .chev {
    color: var(--text-strong);
  }
  .hbar-track {
    display: flex;
    height: 8px;
    background: var(--track);
    border-radius: 999px;
    overflow: hidden;
  }
  .hbar-fill {
    height: 100%;
    min-width: 0;
  }
  .card-metric {
    display: flex;
    align-items: baseline;
    gap: var(--space-2);
    margin-top: var(--space-1);
    font-variant-numeric: tabular-nums;
  }
  .metric-num {
    font-size: 20px;
    line-height: 24px;
    font-weight: 600;
    color: var(--text-strong);
  }
  .metric-verb {
    font-size: 13px;
    color: var(--muted);
  }
  .card-note {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    font-size: 12px;
    color: var(--text);
  }
  .status-dot {
    width: 8px;
    height: 8px;
    border-radius: 999px;
    flex-shrink: 0;
  }
  .dot-ok {
    background: var(--ok);
  }
  .dot-warn {
    background: var(--warn);
  }
  .dot-bad {
    background: var(--bad);
  }
  .panel-box {
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    padding: var(--space-3);
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .events-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
  }
  .events-head h3 {
    margin: 0;
    font-size: 15px;
    font-weight: 500;
    color: var(--text-strong);
  }
  .events-head :global(.hours-select) {
    min-width: 72px;
  }
  .events-empty {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    font-size: 12.5px;
    color: var(--text);
    padding: var(--space-1) 0;
  }
  .events-wrap {
    overflow-x: auto;
  }
  .events-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 12.5px;
  }
  .events-table th,
  .events-table td {
    text-align: left;
    padding: var(--space-2) var(--space-2) var(--space-2) 0;
    border-bottom: 1px solid var(--border-soft);
    vertical-align: top;
  }
  .events-table th {
    color: var(--muted);
    font-weight: 500;
    font-size: 12px;
  }
  .events-table tbody tr:last-child td {
    border-bottom: 0;
  }
  .col-reason {
    font-family: var(--mono);
    font-weight: 600;
    white-space: nowrap;
  }
  .col-obj {
    white-space: nowrap;
  }
  .obj-link {
    all: unset;
    cursor: pointer;
    font-family: var(--mono);
    font-size: 12px;
    color: var(--accent);
  }
  .obj-link:hover {
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .obj-link:focus-visible {
    outline: 1px solid var(--accent);
    outline-offset: 2px;
    border-radius: var(--radius);
  }
  .ns-tag {
    margin-left: var(--space-1);
    font-size: 11px;
    color: var(--muted);
  }
  .col-msg {
    color: var(--text);
    word-break: break-word;
  }
  .msg-wrap {
    display: flex;
    align-items: flex-start;
    gap: var(--space-1);
    min-width: 0;
  }
  .msg-text {
    flex: 1;
    min-width: 0;
    user-select: text;
    -webkit-user-select: text;
  }
  .msg-text.clamped {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .msg-toggle {
    flex-shrink: 0;
    min-height: 0;
    height: 18px;
    padding: 0 6px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--bg);
    color: var(--muted);
    font-family: var(--mono);
    font-size: 11px;
    line-height: 1;
    cursor: pointer;
  }
  .msg-toggle:hover,
  .msg-toggle.active {
    color: var(--text-strong);
    border-color: var(--muted);
    background: var(--hover);
  }
  .msg-toggle:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 1px;
  }
  .col-count,
  .col-age {
    width: 64px;
    text-align: right;
    white-space: nowrap;
    font-variant-numeric: tabular-nums;
    padding-right: 0;
  }
  .mono {
    font-family: var(--mono);
    font-size: 12px;
  }
  .muted {
    color: var(--muted);
  }
  .empty-cards {
    margin: 0;
    font-size: 12.5px;
  }
</style>
