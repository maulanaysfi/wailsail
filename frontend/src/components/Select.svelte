<script lang="ts" module>
  export interface SelectOption<T extends string | number = string> {
    value: T;
    label: string;
  }
  let nextListboxId = 0;
</script>

<script lang="ts" generics="T extends string | number = string">
  import { tick } from "svelte";
  import { cssZoom } from "../lib/dom";

  let {
    value = $bindable(),
    options,
    onchange,
    disabled = false,
    id,
    class: className = "",
    ariaLabel,
    title,
    placeholder = "Select…",
  }: {
    value: T;
    options: readonly SelectOption<T>[];
    onchange?: (value: T) => void;
    disabled?: boolean;
    id?: string;
    class?: string;
    ariaLabel?: string;
    title?: string;
    placeholder?: string;
  } = $props();

  let open = $state(false);
  let activeIdx = $state(-1);
  let triggerEl: HTMLButtonElement | undefined = $state();
  let menuEl: HTMLDivElement | undefined = $state();
  let pos = $state({ x: 0, y: 0, minW: 120, maxH: 260 });
  const listboxId = `select-menu-${++nextListboxId}`;

  const selectedIndex = $derived(options.findIndex((o) => o.value === value));
  const selectedLabel = $derived(selectedIndex >= 0 ? options[selectedIndex].label : placeholder);
  const triggerTitle = $derived(title ?? (ariaLabel ? `${ariaLabel}: ${selectedLabel}` : selectedLabel));

  function positionMenu() {
    if (!triggerEl) return;
    const z = cssZoom();
    const rect = triggerEl.getBoundingClientRect();
    const left = rect.left / z;
    const top = rect.top / z;
    const bottom = rect.bottom / z;
    const width = Math.round(rect.width / z);
    const vpW = window.innerWidth / z;
    const vpH = window.innerHeight / z;
    const gap = 4;
    const margin = 8;

    const menuW = menuEl ? menuEl.offsetWidth : width;
    const menuH = menuEl ? menuEl.offsetHeight : Math.min(260, options.length * 28 + 10);
    const spaceBelow = vpH - bottom - margin - gap;
    const spaceAbove = top - margin - gap;
    const openUp = spaceBelow < Math.min(menuH, 180) && spaceAbove > spaceBelow;
    const maxH = Math.max(96, Math.min(280, Math.floor(openUp ? spaceAbove : spaceBelow)));
    const usedH = Math.min(menuH, maxH);
    const y = openUp ? Math.max(margin, top - gap - usedH) : Math.min(vpH - margin - usedH, bottom + gap);
    const x = Math.min(Math.max(margin, left), Math.max(margin, vpW - Math.max(width, menuW) - margin));

    pos = { x, y, minW: width, maxH };
  }

  async function openMenu() {
    if (disabled || options.length === 0) return;
    activeIdx = selectedIndex >= 0 ? selectedIndex : 0;
    open = true;
    positionMenu();
    await tick();
    positionMenu();
    const activeBtn = menuEl?.querySelector<HTMLButtonElement>('[data-active="true"]');
    activeBtn?.scrollIntoView({ block: "nearest" });
  }

  function closeMenu(restoreFocus = false) {
    if (!open) return;
    open = false;
    activeIdx = -1;
    if (restoreFocus) triggerEl?.focus();
  }

  function choose(opt: SelectOption<T>) {
    closeMenu(true);
    if (opt.value !== value) {
      value = opt.value;
      onchange?.(opt.value);
    }
  }

  function onTriggerKeyDown(e: KeyboardEvent) {
    if (disabled) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (!open) {
        void openMenu();
        return;
      }
      const step = e.key === "ArrowDown" ? 1 : -1;
      activeIdx = Math.max(0, Math.min(options.length - 1, (activeIdx < 0 ? 0 : activeIdx) + step));
      return;
    }
    if (e.key === "Home" && open && options.length > 0) {
      e.preventDefault();
      activeIdx = 0;
      return;
    }
    if (e.key === "End" && open && options.length > 0) {
      e.preventDefault();
      activeIdx = options.length - 1;
      return;
    }
    if (e.key === "Enter" || e.key === " ") {
      if (open && activeIdx >= 0 && activeIdx < options.length) {
        e.preventDefault();
        choose(options[activeIdx]);
        return;
      }
      if (!open && e.key === " ") {
        e.preventDefault();
        void openMenu();
      }
      return;
    }
    if (open && e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
      const q = e.key.toLowerCase();
      const start = (activeIdx + 1) % options.length;
      for (let i = 0; i < options.length; i++) {
        const idx = (start + i) % options.length;
        if (options[idx].label.toLowerCase().startsWith(q)) {
          activeIdx = idx;
          menuEl?.querySelectorAll<HTMLButtonElement>(".select-option")[idx]?.scrollIntoView({ block: "nearest" });
          break;
        }
      }
    }
  }

  $effect(() => {
    if (!open) return;
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node;
      if (menuEl?.contains(target) || triggerEl?.contains(target)) return;
      closeMenu(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        closeMenu(true);
      } else if (e.key === "Tab") {
        closeMenu(false);
      }
    };
    const onScroll = (e: Event) => {
      if (menuEl && menuEl.contains(e.target as Node)) return;
      closeMenu(false);
    };
    const onBlur = () => closeMenu(false);
    window.addEventListener("pointerdown", onPointerDown, true);
    window.addEventListener("keydown", onKeyDown, true);
    window.addEventListener("scroll", onScroll, true);
    window.addEventListener("resize", positionMenu);
    window.addEventListener("blur", onBlur);
    return () => {
      window.removeEventListener("pointerdown", onPointerDown, true);
      window.removeEventListener("keydown", onKeyDown, true);
      window.removeEventListener("scroll", onScroll, true);
      window.removeEventListener("resize", positionMenu);
      window.removeEventListener("blur", onBlur);
    };
  });
</script>

<button
  {id}
  type="button"
  bind:this={triggerEl}
  class={`select-trigger ${className}`.trim()}
  class:open
  {disabled}
  aria-label={ariaLabel}
  aria-controls={listboxId}
  aria-haspopup="listbox"
  aria-expanded={open}
  role="combobox"
  title={triggerTitle}
  onclick={() => (open ? closeMenu(false) : void openMenu())}
  onkeydown={onTriggerKeyDown}
>
  <span class="select-label">{selectedLabel}</span>
  <svg class="select-chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <polyline points="6 9 12 15 18 9" />
  </svg>
</button>

{#if open}
  <div
    id={listboxId}
    class="select-menu"
    bind:this={menuEl}
    role="listbox"
    aria-label={ariaLabel}
    style={`left:${pos.x}px;top:${pos.y}px;min-width:${pos.minW}px;max-height:${pos.maxH}px`}
  >
    {#each options as opt, i (`${i}\0${String(opt.value)}`)}
      {@const isSelected = opt.value === value}
      {@const isActive = i === activeIdx}
      <button
        type="button"
        role="option"
        aria-selected={isSelected}
        data-active={isActive}
        class="select-option"
        class:selected={isSelected}
        class:active={isActive}
        title={opt.label}
        onmouseenter={() => (activeIdx = i)}
        onclick={() => choose(opt)}
      >
        <span class="option-text">{opt.label}</span>
        {#if isSelected}
          <svg class="option-check" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <polyline points="20 6 9 17 4 12" />
          </svg>
        {/if}
      </button>
    {/each}
  </div>
{/if}

<style>
  .select-trigger {
    display: inline-flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    min-height: var(--control-h-sm);
    padding: var(--space-1) var(--space-2);
    background: var(--bg);
    color: var(--text-strong);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    text-align: left;
    min-width: 0;
  }
  .select-trigger:hover:not(:disabled) {
    background: var(--hover);
    border-color: var(--muted);
  }
  .select-trigger:focus-visible,
  .select-trigger.open {
    outline: 1px solid var(--accent);
    border-color: var(--accent);
  }
  .select-label {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
    flex: 1;
  }
  .select-chevron {
    width: 12px;
    height: 12px;
    flex-shrink: 0;
    color: var(--muted);
  }
  .select-trigger.open .select-chevron {
    transform: rotate(180deg);
  }
  .select-menu {
    position: fixed;
    z-index: 50;
    max-width: min(360px, calc(100vw - 16px));
    padding: var(--space-1);
    background: var(--panel);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    box-shadow: 0 6px 20px rgba(0, 0, 0, 0.38);
    display: flex;
    flex-direction: column;
    gap: 2px;
    overflow-y: auto;
  }
  .select-option {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    width: 100%;
    min-height: 28px;
    padding: var(--space-1) var(--space-2);
    border: 0;
    border-radius: var(--radius);
    background: transparent;
    color: var(--text);
    font-size: 12.5px;
    text-align: left;
  }
  .select-option.active,
  .select-option:hover:not(:disabled) {
    background: var(--hover);
    color: var(--text-strong);
  }
  .select-option.selected {
    background: var(--selected);
    color: var(--text-strong);
    font-weight: 500;
  }
  .select-option:focus-visible {
    outline: 1px solid var(--accent);
    outline-offset: -1px;
  }
  .option-text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
  }
  .option-check {
    width: 13px;
    height: 13px;
    flex-shrink: 0;
    color: var(--accent);
  }
</style>
