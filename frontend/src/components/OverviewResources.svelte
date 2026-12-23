<script lang="ts">
  import { untrack } from "svelte";
  import {
    Kube,
    errorMessage,
    type ClusterResourcesResult,
    type NodeSummary,
    type ResourceGauge,
  } from "../lib/api";
  import { formatCPUMilli, formatMemoryBytes } from "../lib/format";
  import { app } from "../lib/store.svelte";
  import MorphLoader from "./MorphLoader.svelte";

  let data = $state<ClusterResourcesResult | null>(null);
  let loading = $state(true);
  let focusedNs = $state("");
  let loadSeq = 0;
  let lastErr = "";

  async function fetchResources(showLoading = false) {
    const ctx = app.context;
    if (!ctx) return;
    const seq = ++loadSeq;
    if (showLoading) loading = true;
    try {
      const res = await Kube.ClusterResources(ctx);
      if (seq !== loadSeq || app.context !== ctx) return;
      data = res;
      lastErr = "";
    } catch (e) {
      if (seq !== loadSeq || app.context !== ctx) return;
      const msg = errorMessage(e);
      if (msg && msg !== lastErr) {
        lastErr = msg;
        app.toast(msg, "error", { key: `overview-resources:${ctx}` });
      }
    } finally {
      if (seq === loadSeq) loading = false;
    }
  }

  $effect(() => {
    const ctx = app.context;
    app.reconnectNonce;
    if (!ctx) {
      data = null;
      loading = false;
      return;
    }
    const isInitial = untrack(() => !data);
    void fetchResources(isInitial);
    const timer = setInterval(() => void fetchResources(false), 5000);
    return () => {
      loadSeq++;
      clearInterval(timer);
    };
  });

  function pctTone(pct: number): string {
    if (pct >= 95) return "bad";
    if (pct >= 80) return "warn";
    return "ok";
  }

  function pctWidth(pct: number): number {
    return Math.max(0, Math.min(100, pct));
  }
</script>

{#snippet gaugeRow(g: ResourceGauge)}
  <div class="gauge">
    <div class="gauge-head">
      <span class="gauge-label">{g.label}</span>
      <span class="gauge-vals">
        <span class="mono">{g.usedText} / {g.totalText}</span>
        {#if g.available}
          <strong class="pct">{Math.round(g.pct)}%</strong>
        {/if}
      </span>
    </div>
    {#if g.available}
      <div class="rbar-track" title={`${g.label}: ${g.usedText} / ${g.totalText} (${Math.round(g.pct)}%)`}>
        <div class={`rbar-fill tone-bg-${g.tone}`} style={`width:${pctWidth(g.pct)}%`}></div>
      </div>
    {/if}
  </div>
{/snippet}

{#snippet nodeCard(n: NodeSummary, badge?: string)}
  <div class="node-card">
    <button
      type="button"
      class="node-head"
      onclick={() => app.openNodeDetail(n.name)}
      title={`Inspect Node ${n.name}`}
    >
      <span class="node-title">
        <span class="node-name">{n.name}</span>
        {#if badge}
          <span class="pill node-badge">{badge}</span>
        {/if}
      </span>
      <svg class="chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <polyline points="9 18 15 12 9 6" />
      </svg>
    </button>
    <div class="gauge-list">
      {@render gaugeRow(n.cpu)}
      {@render gaugeRow(n.memory)}
      {@render gaugeRow(n.pods)}
    </div>
    <div class="node-msgs">
      {#each n.messages ?? [] as m, i (i)}
        <div class="node-msg">
          <span class={`status-dot dot-${m.tone}`}></span>
          <span>{m.text}</span>
        </div>
      {/each}
    </div>
  </div>
{/snippet}

<section class="overview-page">
  {#if loading && !data}
    <MorphLoader label="Loading cluster resources…" />
  {:else if data}
    <div class="top-grid">
      <section class="panel-box">
        <h3>Cluster</h3>
        <div class="sub-section">
          <div class="sub-label">Usage</div>
          <div class="gauge-list">
            {#each data.usage ?? [] as g (g.label)}
              {@render gaugeRow(g)}
            {/each}
          </div>
        </div>
        <div class="sub-section">
          <div class="sub-label">Allocation</div>
          <div class="gauge-list">
            {#each data.allocation ?? [] as g (g.label)}
              {@render gaugeRow(g)}
            {/each}
          </div>
        </div>
      </section>

      <section class="panel-box">
        <h3>Nodes</h3>
        {#if data.nodeCount === 0}
          <p class="muted empty-msg">No nodes found in cluster.</p>
        {:else}
          <div class="nodes-grid" class:single={!data.lowestNode}>
            {#if data.highestNode}
              {@render nodeCard(data.highestNode, data.lowestNode ? "Highest usage" : undefined)}
            {/if}
            <div class="avg-col">
              <div class="avg-title">Average</div>
              <div class="gauge-list">
                <div class="gauge">
                  <div class="gauge-head">
                    <span class="gauge-label">CPU</span>
                    <strong class="pct">{data.nodeAverage.metricsAvailable ? `${Math.round(data.nodeAverage.cpuPct)}%` : "N/A"}</strong>
                  </div>
                  {#if data.nodeAverage.metricsAvailable}
                    <div class="rbar-track" title={`Average Node CPU usage: ${Math.round(data.nodeAverage.cpuPct)}%`}>
                      <div
                        class={`rbar-fill tone-bg-${pctTone(data.nodeAverage.cpuPct)}`}
                        style={`width:${pctWidth(data.nodeAverage.cpuPct)}%`}
                      ></div>
                    </div>
                  {/if}
                </div>
                <div class="gauge">
                  <div class="gauge-head">
                    <span class="gauge-label">Memory</span>
                    <strong class="pct">{data.nodeAverage.metricsAvailable ? `${Math.round(data.nodeAverage.memoryPct)}%` : "N/A"}</strong>
                  </div>
                  {#if data.nodeAverage.metricsAvailable}
                    <div class="rbar-track" title={`Average Node memory usage: ${Math.round(data.nodeAverage.memoryPct)}%`}>
                      <div
                        class={`rbar-fill tone-bg-${pctTone(data.nodeAverage.memoryPct)}`}
                        style={`width:${pctWidth(data.nodeAverage.memoryPct)}%`}
                      ></div>
                    </div>
                  {/if}
                </div>
                <div class="gauge">
                  <div class="gauge-head">
                    <span class="gauge-label">Pods</span>
                    <strong class="pct">{Math.round(data.nodeAverage.podsPct)}%</strong>
                  </div>
                  <div class="rbar-track" title={`Average Node pod allocation: ${Math.round(data.nodeAverage.podsPct)}%`}>
                    <div
                      class={`rbar-fill tone-bg-${pctTone(data.nodeAverage.podsPct)}`}
                      style={`width:${pctWidth(data.nodeAverage.podsPct)}%`}
                    ></div>
                  </div>
                </div>
              </div>
            </div>
            {#if data.lowestNode}
              {@render nodeCard(data.lowestNode, "Lowest usage")}
            {/if}
          </div>
        {/if}
      </section>
    </div>

    <section class="panel-box workloads-panel">
      <h3>Workloads</h3>
      {#if (data.workloads?.length ?? 0) === 0}
        <p class="muted empty-msg">No active workload pods.</p>
      {:else}
        <div class="workloads-wrap">
          <table class="workloads-table">
            <thead>
              <tr>
                <th>Namespace</th>
                <th class="col-pods">Pods</th>
                <th class="col-usage">CPU Usage</th>
                <th class="col-usage">Memory Usage</th>
              </tr>
            </thead>
            <tbody>
              {#each data.workloads as w (w.namespace)}
                <tr
                  class="workload-row"
                  class:focused={focusedNs === w.namespace}
                  onclick={() => (focusedNs = w.namespace)}
                  ondblclick={() => app.openNamespacePods(w.namespace)}
                >
                  <td class="col-ns">{w.namespace}</td>
                  <td class="col-pods mono">{w.pods}</td>
                  <td class="col-usage">
                    <div class="usage-cell">
                      <span class="usage-text mono">{data.metricsAvailable ? formatCPUMilli(w.cpuMilli) : "N/A"}</span>
                      {#if data.metricsAvailable}
                        <div
                          class="rbar-track"
                          title={`CPU: ${formatCPUMilli(w.cpuMilli)} (${w.cpuClusterPct.toFixed(1)}% of cluster)`}
                        >
                          <div class={`rbar-fill tone-bg-${w.cpuTone}`} style={`width:${pctWidth(w.cpuClusterPct)}%`}></div>
                        </div>
                      {/if}
                    </div>
                  </td>
                  <td class="col-usage">
                    <div class="usage-cell">
                      <span class="usage-text mono">{data.metricsAvailable ? formatMemoryBytes(w.memoryBytes) : "N/A"}</span>
                      {#if data.metricsAvailable}
                        <div
                          class="rbar-track"
                          title={`Memory: ${formatMemoryBytes(w.memoryBytes)} (${w.memoryClusterPct.toFixed(1)}% of cluster)`}
                        >
                          <div class={`rbar-fill tone-bg-${w.memoryTone}`} style={`width:${pctWidth(w.memoryClusterPct)}%`}></div>
                        </div>
                      {/if}
                    </div>
                  </td>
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
  .top-grid {
    display: grid;
    grid-template-columns: minmax(280px, 1fr) minmax(440px, 2fr);
    gap: var(--space-3);
    align-items: stretch;
  }
  @media (max-width: 960px) {
    .top-grid {
      grid-template-columns: 1fr;
    }
  }
  .panel-box {
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    padding: var(--space-3);
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    min-width: 0;
  }
  h3 {
    margin: 0;
    font-size: 16px;
    font-weight: 500;
    color: var(--text-strong);
  }
  .sub-section {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .sub-label {
    font-size: 13px;
    font-weight: 500;
    color: var(--text);
  }
  .gauge-list {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .gauge {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .gauge-head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: var(--space-2);
    font-size: 12px;
  }
  .gauge-label {
    color: var(--text);
  }
  .gauge-vals {
    display: inline-flex;
    align-items: baseline;
    gap: var(--space-2);
    color: var(--muted);
    font-variant-numeric: tabular-nums;
  }
  .pct {
    color: var(--text-strong);
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
  .rbar-track {
    height: 8px;
    background: var(--track);
    border-radius: 999px;
    overflow: hidden;
  }
  .rbar-fill {
    height: 100%;
    border-radius: 999px;
  }
  .nodes-grid {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(136px, 0.78fr) minmax(0, 1fr);
    gap: var(--space-3);
    align-items: stretch;
    flex: 1;
  }
  .nodes-grid.single {
    grid-template-columns: minmax(0, 1fr) minmax(136px, 0.78fr);
  }
  @media (max-width: 780px) {
    .nodes-grid,
    .nodes-grid.single {
      grid-template-columns: 1fr;
    }
  }
  .node-card {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    height: 100%;
    padding: var(--space-3);
    background: var(--bg);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    min-width: 0;
  }
  .node-head {
    all: unset;
    cursor: pointer;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    color: var(--text-strong);
  }
  .node-head:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: var(--radius);
  }
  .node-title {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    min-width: 0;
  }
  .node-name {
    font-size: 15px;
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .node-badge {
    flex-shrink: 0;
    font-weight: 400;
  }
  .chev {
    width: 14px;
    height: 14px;
    color: var(--muted);
    flex-shrink: 0;
  }
  .node-head:hover .chev {
    color: var(--text-strong);
  }
  .node-msgs {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    margin-top: auto;
    padding-top: var(--space-1);
  }
  .node-msg {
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
  .avg-col {
    display: flex;
    flex-direction: column;
    justify-content: center;
    gap: var(--space-2);
    padding: var(--space-2);
  }
  .avg-title {
    font-size: 15px;
    font-weight: 500;
    color: var(--text-strong);
  }
  .workloads-wrap {
    overflow-x: auto;
  }
  .workloads-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 12.5px;
  }
  .workloads-table th,
  .workloads-table td {
    text-align: left;
    padding: var(--space-2) var(--space-3) var(--space-2) 0;
    border-bottom: 1px solid var(--border-soft);
    vertical-align: middle;
  }
  .workloads-table th {
    color: var(--muted);
    font-weight: 500;
    font-size: 12px;
    border-bottom-color: var(--border);
  }
  .workloads-table tbody tr:last-child td {
    border-bottom: 0;
  }
  .workloads-table tbody tr.workload-row {
    cursor: pointer;
  }
  .workloads-table tbody tr.workload-row:hover {
    background: var(--hover);
  }
  .workloads-table tbody tr.workload-row.focused {
    background: var(--selected);
  }
  .col-ns {
    color: var(--text-strong);
    white-space: nowrap;
  }
  .col-pods {
    width: 72px;
    text-align: right;
    font-variant-numeric: tabular-nums;
    padding-right: var(--space-4);
  }
  .col-usage {
    width: 28%;
    min-width: 180px;
  }
  .col-usage:last-child {
    padding-right: 0;
  }
  .usage-cell {
    display: grid;
    grid-template-columns: 64px minmax(80px, 1fr);
    align-items: center;
    gap: var(--space-2);
  }
  .usage-text {
    color: var(--text);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .mono {
    font-family: var(--mono);
    font-size: 12px;
  }
  .muted {
    color: var(--muted);
  }
  .empty-msg {
    margin: 0;
    font-size: 12.5px;
  }
</style>
