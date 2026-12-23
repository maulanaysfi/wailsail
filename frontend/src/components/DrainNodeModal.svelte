<script lang="ts">
  import { app } from "../lib/store.svelte";

  let { nodeName, onClose }: { nodeName: string; onClose: () => void } = $props();

  let ignoreDaemonSets = $state(true);
  let deleteEmptyDirData = $state(false);
  let force = $state(false);
  let disableEviction = $state(false);
  let graceRaw = $state("");
  let busy = $state(false);

  async function submit(e: Event) {
    e.preventDefault();
    const trimmed = graceRaw.trim();
    let gracePeriodSeconds = -1;
    if (trimmed !== "") {
      const parsed = Number(trimmed);
      if (!Number.isInteger(parsed) || parsed < 0) {
        app.toast("Grace period must be a non-negative integer", "error");
        return;
      }
      gracePeriodSeconds = parsed;
    }
    busy = true;
    try {
      const ok = await app.drainNode(nodeName, {
        ignoreDaemonSets,
        deleteEmptyDirData,
        force,
        disableEviction,
        gracePeriodSeconds,
      });
      if (ok) onClose();
    } finally {
      busy = false;
    }
  }
</script>

<div class="backdrop" role="presentation" onclick={(e) => e.target === e.currentTarget && !busy && onClose()}>
  <div class="modal drain-modal" role="dialog" aria-modal="true" aria-labelledby="drain-title">
    <form onsubmit={submit}>
    <header>
      <h3 id="drain-title">Drain node {nodeName}?</h3>
      <button type="button" class="ghost icon" onclick={onClose} disabled={busy} title="Close drain dialog" aria-label="Close">✕</button>
    </header>
    <p class="muted drain-desc">
      The node will be cordoned first, then eligible pods will be evicted according to the options below.
    </p>
    <div class="checks">
      <label class="check-row">
        <input type="checkbox" bind:checked={ignoreDaemonSets} disabled={busy} />
        <span>Ignore DaemonSet-managed pods</span>
      </label>
      <label class="check-row">
        <input type="checkbox" bind:checked={deleteEmptyDirData} disabled={busy} />
        <span>Delete emptyDir data</span>
      </label>
      <label class="check-row">
        <input type="checkbox" bind:checked={force} disabled={busy} />
        <span>Force drain unmanaged pods (no controller)</span>
      </label>
      <label class="check-row">
        <input type="checkbox" bind:checked={disableEviction} disabled={busy} />
        <span>Disable Eviction API (delete pods directly)</span>
      </label>
    </div>
    <label class="grace-row">
      <span>Grace period (seconds)</span>
      <input type="number" min="0" placeholder="Pod default" bind:value={graceRaw} disabled={busy} />
    </label>
    <div class="actions">
      <button type="button" onclick={onClose} disabled={busy} title="Cancel draining">Cancel</button>
      <button type="submit" class="danger" disabled={busy} title={`Drain node ${nodeName}`}>
        {busy ? "Draining…" : "Drain node"}
      </button>
    </div>
    </form>
  </div>
</div>

<style>
  .drain-modal {
    min-width: 420px;
    width: 460px;
  }
  .drain-desc {
    margin: 0 0 var(--space-3);
    font-size: 12.5px;
    line-height: 1.45;
  }
  .checks {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    margin-bottom: var(--space-3);
  }
  .check-row {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    font-size: 12.5px;
    color: var(--text-strong);
    cursor: pointer;
  }
  .grace-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-3);
    font-size: 12.5px;
    color: var(--muted);
    margin-bottom: var(--space-3);
  }
  .grace-row input {
    width: 140px;
    height: var(--control-h);
  }
  .actions {
    display: flex;
    justify-content: flex-end;
    gap: var(--space-2);
  }
</style>
