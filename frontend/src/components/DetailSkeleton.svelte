<script lang="ts">
  let { mode = "overview" }: { mode?: "overview" | "yaml" } = $props();
</script>

<div class="skeleton" role="status" aria-label="Loading details">
  {#if mode === "yaml"}
    {#each [44, 62, 38, 70, 56, 48, 66, 42, 58, 36] as w, i (i)}
      <div class="sk-line sk-shimmer" style={`width:${w}%`}></div>
    {/each}
  {:else}
    <div class="sk-section">
      <div class="sk-heading sk-shimmer"></div>
      <div class="sk-grid">
        {#each [48, 72, 36, 60, 42, 68] as w, i (i)}
          <div class="sk-key sk-shimmer"></div>
          <div class="sk-val sk-shimmer" style={`width:${w}%`}></div>
        {/each}
      </div>
    </div>
    <div class="sk-section">
      <div class="sk-heading sk-shimmer"></div>
      <div class="sk-grid">
        {#each [52, 40, 64, 34] as w, i (i)}
          <div class="sk-key sk-shimmer"></div>
          <div class="sk-val sk-shimmer" style={`width:${w}%`}></div>
        {/each}
      </div>
    </div>
    <div class="sk-section">
      <div class="sk-heading sk-shimmer"></div>
      {#each [96, 84, 72] as w, i (i)}
        <div class="sk-row sk-shimmer" style={`width:${w}%`}></div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .skeleton {
    display: flex;
    flex-direction: column;
    gap: var(--space-4);
    padding: var(--space-3);
    min-width: 0;
  }
  .sk-section {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .sk-heading {
    height: 12px;
    width: 112px;
    border-radius: var(--radius);
  }
  .sk-grid {
    display: grid;
    grid-template-columns: 128px minmax(0, 1fr);
    gap: var(--space-2) var(--space-3);
    align-items: center;
  }
  .sk-key {
    height: 12px;
    width: 84px;
    border-radius: var(--radius);
  }
  .sk-val,
  .sk-row,
  .sk-line {
    height: 12px;
    border-radius: var(--radius);
  }
  .sk-row {
    height: 18px;
  }
  .sk-shimmer {
    background: linear-gradient(
      90deg,
      var(--border-soft) 0%,
      var(--hover) 50%,
      var(--border-soft) 100%
    );
    background-size: 220% 100%;
    animation: wailsail-shimmer 1.3s ease-in-out infinite;
  }
  @keyframes wailsail-shimmer {
    0% {
      background-position: 200% 0;
    }
    100% {
      background-position: -200% 0;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .sk-shimmer {
      animation: none;
      background: var(--border-soft);
    }
  }
</style>
