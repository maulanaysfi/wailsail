<script lang="ts">
  import type { HttpRouteField, HttpRouteSection } from "../lib/specs";

  let { sections, resetKey }: { sections: HttpRouteSection[]; resetKey: string } = $props();

  let expanded = $state<Record<string, boolean>>({});

  $effect(() => {
    resetKey;
    expanded = {};
  });

  function toggle(id: string) {
    expanded = { ...expanded, [id]: !expanded[id] };
  }
</script>

{#snippet renderFields(fields: HttpRouteField[])}
  <div class="hr-indent">
    {#each fields as f, idx (`${f.key}:${idx}`)}
      {#if f.listItem && f.children && f.children.length > 0}
        {@const first = f.children[0]}
        {@const rest = f.children.slice(1)}
        <div class="hr-list-item">
          <span class="hr-dash">-</span>
          <div class="hr-list-body">
            {#if first.children && first.children.length > 0}
              <div class="hr-node">
                <div class="hr-key">{first.key}:</div>
                {@render renderFields(first.children)}
              </div>
            {:else}
              <div class="hr-leaf">
                {#if first.key}<span class="hr-key">{first.key}:</span>{/if}
                <span class={`val-text ${first.mono ? "mono " : ""}${first.tone ? `tone-${first.tone}` : ""}`}>{first.value}</span>
              </div>
            {/if}
            {#if rest.length > 0}
              {#each rest as rf, rIdx (`${rf.key}:${rIdx}`)}
                {#if rf.children && rf.children.length > 0}
                  <div class="hr-node">
                    <div class="hr-key">{rf.key}:</div>
                    {@render renderFields(rf.children)}
                  </div>
                {:else}
                  <div class="hr-leaf">
                    <span class="hr-key">{rf.key}:</span>
                    <span class={`val-text ${rf.mono ? "mono " : ""}${rf.tone ? `tone-${rf.tone}` : ""}`}>{rf.value}</span>
                  </div>
                {/if}
              {/each}
            {/if}
          </div>
        </div>
      {:else if f.listItem}
        <div class="hr-leaf">
          <span class="hr-dash">-</span>
          <span class={`val-text ${f.mono ? "mono " : ""}${f.tone ? `tone-${f.tone}` : ""}`}>{f.value}</span>
        </div>
      {:else if f.children && f.children.length > 0}
        <div class="hr-node">
          <div class="hr-key">{f.key}:</div>
          {@render renderFields(f.children)}
        </div>
      {:else}
        <div class="hr-leaf">
          <span class="hr-key">{f.key}:</span>
          <span class={`val-text ${f.mono ? "mono " : ""}${f.tone ? `tone-${f.tone}` : ""}`}>{f.value}</span>
        </div>
      {/if}
    {/each}
  </div>
{/snippet}

{#each sections as sec (sec.id)}
  <div class="hr-sec">
    <div class="hr-sec-title">{sec.title}</div>
    <div class="hr-entries">
      {#each sec.entries as entry (entry.id)}
        {@const open = !!expanded[entry.id]}
        <div class="hr-entry">
          <div class="hr-head">
            <span class="mono val-text hr-name">{entry.name}</span>
            {#if entry.fields.length > 0}
              <button
                type="button"
                class="hr-toggle"
                aria-expanded={open}
                onclick={() => toggle(entry.id)}
                title={open ? `Hide details for ${entry.name}` : `Show details for ${entry.name}`}
              >{open ? "Show less" : "Show more"}</button>
            {/if}
          </div>
          {#if open && entry.fields.length > 0}
            {@render renderFields(entry.fields)}
          {/if}
        </div>
      {/each}
    </div>
  </div>
{/each}

<style>
  .hr-sec {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    margin-bottom: var(--space-2);
    font-size: 12.5px;
  }
  .hr-sec:last-child {
    margin-bottom: 0;
  }
  .hr-sec-title {
    font-size: 12px;
    color: var(--muted);
    font-weight: 500;
  }
  .hr-entries {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    padding-left: var(--space-3);
  }
  .hr-entry {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .hr-head {
    display: flex;
    align-items: baseline;
    gap: var(--space-2);
    min-width: 0;
  }
  .hr-name {
    color: var(--text-strong);
    word-break: break-all;
  }
  .hr-toggle {
    all: unset;
    cursor: pointer;
    font-size: 11.5px;
    color: var(--accent);
    white-space: nowrap;
  }
  .hr-toggle:hover {
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .hr-toggle:focus-visible {
    outline: 1px solid var(--accent);
    outline-offset: 2px;
    border-radius: var(--radius);
  }
  .hr-indent {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    padding-left: var(--space-3);
    border-left: 1px solid var(--border-soft);
    margin-left: 2px;
  }
  .hr-node {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .hr-list-item {
    display: flex;
    align-items: baseline;
    gap: var(--space-1);
    min-width: 0;
  }
  .hr-list-body {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    flex: 1;
    min-width: 0;
  }
  .hr-dash {
    color: var(--muted);
    font-family: var(--mono);
    font-size: 12px;
    flex-shrink: 0;
  }
  .hr-leaf {
    display: flex;
    align-items: baseline;
    gap: var(--space-2);
    font-size: 12.5px;
    min-width: 0;
    word-break: break-word;
  }
  .hr-key {
    color: var(--muted);
    font-size: 12px;
    flex-shrink: 0;
  }
  .mono {
    font-family: var(--mono);
    font-size: 12px;
  }
</style>
