<script lang="ts">
  import { tick, untrack } from "svelte";
  import {
    Kube,
    newStreamId,
    on,
    topics,
    errorMessage,
    type Column,
    type ContainerMetrics,
    type Row,
    type WatchEvent,
  } from "../lib/api";
  import { startPointerDrag } from "../lib/dom";
  import { app, cssZoom, refOf } from "../lib/store.svelte";
  import {
    age,
    buildResourceMeter,
    clearMeasureTextCache,
    compareCells,
    eventReasonTone,
    eventTypeTone,
    formatCPUMilli,
    formatMemoryBytes,
    measureTextWidth,
    toneFor,
    type ResourceMeter,
  } from "../lib/format";
  import { kindKey, resourceKey } from "../lib/resources";
  import { unreadyWorkloadCells, workloadColumnIndices } from "../lib/specs";
  import RowContextMenu, { buildRowMenuItems } from "./RowContextMenu.svelte";
  import MorphLoader from "./MorphLoader.svelte";

  let { active = true }: { active?: boolean } = $props();

  const ROW_H = 32;
  const MIN_COL_W = 48;

  const rows = new Map<string, Row>();
  let version = $state(0);
  let totalRows = $state(0);
  let columns = $state<Column[]>([]);
  let podMetrics = $state<Record<string, ContainerMetrics>>({});
  let nodeMetrics = $state<Record<string, ContainerMetrics>>({});
  let nodeAlloc = $state<Record<string, ContainerMetrics>>({});
  let metricsAvailable = $state(false);
  let loading = $state(true);
  let hasError = $state(false);
  let lastWatchErr = "";
  let filter = $state("");
  let sortKey = $state("name");
  let sortAsc = $state(true);
  let scrollTop = $state(0);
  let savedScrollTop = 0;
  let gridEl: HTMLDivElement | undefined = $state();
  let viewportH = $state(600);

  let colWidths = $state<Record<string, number>>({});
  let resizingKey = $state("");
  let draggingKey = $state("");
  let dropTargetKey = $state("");
  let dropAfter = $state(false);
  let headerRowEl: HTMLTableRowElement | undefined = $state();
  let fontGen = $state(0);
  let focusedKey = $state("");
  let menu = $state<{ row: Row; x: number; y: number } | null>(null);
  let expandedMsgs = $state<Record<string, boolean>>({});
  let truncatedMsgs = $state<Record<string, boolean>>({});

  $effect(() => {
    if (typeof document === "undefined" || !document.fonts) return;
    const invalidate = () => {
      clearMeasureTextCache();
      fontGen++;
    };
    document.fonts.ready.then(invalidate);
    document.fonts.addEventListener?.("loadingdone", invalidate);
    return () => {
      document.fonts.removeEventListener?.("loadingdone", invalidate);
    };
  });

  const allNamespaces = $derived(!!app.current?.namespaced && app.namespace === "");
  const curKindKey = $derived(app.current ? kindKey(app.current) : "");
  const isPod = $derived(curKindKey === "/Pod");
  const isNode = $derived(curKindKey === "/Node");
  const isEvent = $derived(curKindKey === "/Event");
  const isDisconnected = $derived(app.clusterStatus === "disconnected");
  const resScopeKey = $derived(app.current ? resourceKey(app.current) : "_");

  // Start a watch whenever the context, resource type, namespace or reconnect state changes.
  $effect(() => {
    const ctx = app.context;
    const r = app.current;
    const ns = r?.namespaced ? app.namespace : "";
    app.reconnectNonce;
    if (!ctx || !r) return;
    untrack(() => {
      rows.clear();
      totalRows = 0;
      columns = [];
      loading = true;
      hasError = false;
      lastWatchErr = "";
      scrollTop = 0;
      savedScrollTop = 0;
      if (gridEl) gridEl.scrollTop = 0;
      focusedKey = "";
      menu = null;
      expandedMsgs = {};
      truncatedMsgs = {};
      version++;
    });
    const reportWatchError = (msg: string) => {
      hasError = true;
      loading = false;
      if (msg && msg !== lastWatchErr) {
        lastWatchErr = msg;
        app.toast(msg, "error", { key: `watch:${resScopeKey}` });
      }
    };
    const id = newStreamId();
    const off = on<WatchEvent>(topics.watch(id), (ev) => {
      if (ev.reset) {
        rows.clear();
        if (ev.columns) columns = ev.columns;
        loading = false;
        if (!ev.error) {
          hasError = false;
          lastWatchErr = "";
        }
      }
      for (const r of ev.upserts ?? []) rows.set(r.key, r);
      for (const k of ev.deletes ?? []) rows.delete(k);
      totalRows = rows.size;
      if (ev.error) reportWatchError(ev.error);
      version++;
    });
    Kube.Watch(ctx, refOf(r), ns, id).catch((e) => {
      reportWatchError(errorMessage(e));
    });
    return () => {
      off();
      Kube.StopWatch(id);
    };
  });

  // Poll live Pod or Node metrics while on the Pod or Node page and visible.
  $effect(() => {
    const ctx = app.context;
    const ns = app.namespace;
    const podView = isPod;
    const nodeView = isNode;
    if (!ctx || (!podView && !nodeView)) {
      podMetrics = {};
      nodeMetrics = {};
      nodeAlloc = {};
      metricsAvailable = false;
      return;
    }
    if (!active) return;
    let cancelled = false;
    const pull = () => {
      if (podView) {
        Kube.PodMetrics(ctx, ns)
          .then((res) => {
            if (cancelled) return;
            metricsAvailable = !!res?.available;
            podMetrics = (res?.metrics as Record<string, ContainerMetrics>) ?? {};
          })
          .catch(() => {});
      } else {
        Kube.NodeMetrics(ctx)
          .then((res) => {
            if (cancelled) return;
            metricsAvailable = !!res?.available;
            nodeMetrics = (res?.metrics as Record<string, ContainerMetrics>) ?? {};
            nodeAlloc = (res?.allocatable as Record<string, ContainerMetrics>) ?? {};
          })
          .catch(() => {});
      }
    };
    pull();
    const timer = setInterval(pull, 5000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  });

  // Restore scrollTop after switching back from a PageTab (hiding resets scrollTop in WebKitGTK).
  $effect(() => {
    if (!active || !gridEl) return;
    const target = savedScrollTop;
    tick().then(() => {
      if (gridEl && active) {
        gridEl.scrollTop = target;
        scrollTop = target;
      }
    });
  });

  function podUsageFor(r: Row): ContainerMetrics | undefined {
    const base = `${r.namespace}/${r.name}`;
    const mainName = r.podResources?.container;
    if (mainName && podMetrics[`${base}/${mainName}`]) {
      return podMetrics[`${base}/${mainName}`];
    }
    return podMetrics[base];
  }

  function usageFor(r: Row): ContainerMetrics | undefined {
    return isNode ? nodeMetrics[r.name] : podUsageFor(r);
  }

  function podMeterFor(r: Row, kind: "cpu" | "memory"): ResourceMeter {
    if (isNode) {
      const u = nodeMetrics[r.name];
      const alloc = nodeAlloc[r.name];
      if (kind === "cpu") {
        const lim = alloc && alloc.cpuMilli > 0 ? formatCPUMilli(alloc.cpuMilli) : undefined;
        return buildResourceMeter("cpu", u ? u.cpuMilli : null, undefined, lim, metricsAvailable, isDisconnected);
      }
      const lim = alloc && alloc.memoryBytes > 0 ? String(alloc.memoryBytes) : undefined;
      return buildResourceMeter("memory", u ? u.memoryBytes : null, undefined, lim, metricsAvailable, isDisconnected);
    }
    const u = podUsageFor(r);
    const pr = r.podResources;
    if (kind === "cpu") {
      return buildResourceMeter("cpu", u ? u.cpuMilli : null, pr?.cpuRequest, pr?.cpuLimit, metricsAvailable, isDisconnected);
    }
    return buildResourceMeter("memory", u ? u.memoryBytes : null, pr?.memoryRequest, pr?.memoryLimit, metricsAvailable, isDisconnected);
  }

  const maxMeterPx = $derived.by<{ cpu: number; memory: number }>(() => {
    version;
    podMetrics;
    nodeMetrics;
    metricsAvailable;
    isDisconnected;
    fontGen;
    if ((!isPod && !isNode) || !metricsAvailable || isDisconnected) return { cpu: 0, memory: 0 };
    const font = '12px "Google Sans Flex", -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif';
    const cpuTexts = new Set<string>();
    const memTexts = new Set<string>();
    for (const r of rows.values()) {
      const u = isNode ? nodeMetrics[r.name] : podUsageFor(r);
      cpuTexts.add(u ? formatCPUMilli(u.cpuMilli) : "—");
      memTexts.add(u ? formatMemoryBytes(u.memoryBytes) : "—");
    }
    let cpu = 0;
    for (const ct of cpuTexts) cpu = Math.max(cpu, measureTextWidth(ct, font, true));
    let memory = 0;
    for (const mt of memTexts) memory = Math.max(memory, measureTextWidth(mt, font, true));
    return { cpu, memory };
  });

  const workloadColIdx = $derived.by(() => workloadColumnIndices(columns));

  interface DisplayCol {
    key: string;
    id: string;
    label: string;
    defaultWidth: number;
    get: (r: Row) => string;
    meter?: "cpu" | "memory";
    status?: boolean;
    eventCol?: "type" | "reason" | "message";
  }

  function defaultWidthFor(name: string, index: number): number {
    const n = name.toLowerCase();
    if (index === 0 || n === "name") return 240;
    if (n === "namespace") return 136;
    if (n === "message") return 360;
    if (n === "cpu usage" || n === "memory usage") return 168;
    if (n === "ready" || n === "restarts" || n === "age" || n === "revision" || n === "desired" || n === "current" || n === "up-to-date" || n === "available") return 88;
    if (n === "status" || n === "phase" || n === "type" || n === "roles" || n === "app version") return 120;
    if (n === "ip" || n === "cluster-ip" || n === "external-ip" || n === "internal-ip") return 136;
    if (n === "node" || n === "nominated node") return 168;
    if (n === "containers" || n === "images" || n === "selector" || n === "ports" || n === "chart") return 200;
    return 144;
  }

  const eventTypeColIdx = $derived.by(() => {
    if (!isEvent) return -1;
    return columns.findIndex((c) => c.name.toLowerCase() === "type");
  });

  function toggleMsg(key: string) {
    expandedMsgs = { ...expandedMsgs, [key]: !expandedMsgs[key] };
  }

  function detectOverflow(el: HTMLElement, key: string) {
    let curKey = key;
    const measure = () => {
      if (expandedMsgs[curKey]) return;
      const isOver = el.scrollWidth > el.clientWidth + 1;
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

  const baseCols = $derived.by<DisplayCol[]>(() => {
    const out: DisplayCol[] = [];
    const podUsageCols: DisplayCol[] =
      isPod || isNode
        ? [
            {
              key: "cpu-usage",
              id: "CPU Usage",
              label: "CPU Usage",
              defaultWidth: 168,
              meter: "cpu",
              get: (r) => podMeterFor(r, "cpu").plainText,
            },
            {
              key: "memory-usage",
              id: "Memory Usage",
              label: "Memory Usage",
              defaultWidth: 168,
              meter: "memory",
              get: (r) => podMeterFor(r, "memory").plainText,
            },
          ]
        : [];
    let insertedUsage = false;

    columns.forEach((c, i) => {
      const lowerName = c.name.toLowerCase();
      const isStatus = c.name === "Status" || c.name === "Phase" || c.name === "Sync Status";
      const eventCol = isEvent
        ? lowerName === "type"
          ? "type"
          : lowerName === "reason"
            ? "reason"
            : lowerName === "message"
              ? "message"
              : undefined
        : undefined;
      out.push({
        key: `c${i}`,
        id: c.name,
        label: c.name,
        defaultWidth: defaultWidthFor(c.name, i),
        get: (r) => r.cells[i] ?? "",
        status: isStatus,
        eventCol,
      });
      if (i === 0 && allNamespaces) {
        out.push({
          key: "namespace",
          id: "Namespace",
          label: "Namespace",
          defaultWidth: defaultWidthFor("Namespace", -1),
          get: (r) => r.namespace,
        });
      }
      if (isStatus && !insertedUsage && podUsageCols.length) {
        out.push(...podUsageCols);
        insertedUsage = true;
      }
    });
    if (columns.length === 0) {
      out.push({ key: "name", id: "Name", label: "Name", defaultWidth: 240, get: (r) => r.name });
    }
    if (!insertedUsage && podUsageCols.length) {
      out.push(...podUsageCols);
    }
    out.push({
      key: "age",
      id: "Age",
      label: "Age",
      defaultWidth: 88,
      get: (r) => age(r.created, app.now),
    });
    return out;
  });

  const displayCols = $derived.by<DisplayCol[]>(() => {
    const order = app.settings.columnOrders?.[resScopeKey];
    if (!order || order.length === 0) return baseCols;
    const byId = new Map<string, DisplayCol>();
    for (const c of baseCols) {
      byId.set(c.id, c);
      byId.set(c.key, c);
    }
    const used = new Set<string>();
    const ordered: DisplayCol[] = [];
    for (const token of order) {
      const col = byId.get(token);
      if (col && !used.has(col.key)) {
        ordered.push(col);
        used.add(col.key);
      }
    }
    for (const col of baseCols) {
      if (!used.has(col.key)) ordered.push(col);
    }
    return ordered;
  });

  function widthKey(c: DisplayCol): string {
    return `${resScopeKey}:${c.id}`;
  }

  function colWidth(c: DisplayCol): number {
    const wk = widthKey(c);
    return colWidths[wk] ?? app.settings.columnWidths?.[wk] ?? c.defaultWidth;
  }

  const totalTableW = $derived(
    displayCols.reduce((sum, c) => sum + colWidth(c), 0),
  );

  function startColResize(e: PointerEvent, c: DisplayCol) {
    e.stopPropagation();
    e.preventDefault();
    const wk = widthKey(c);
    const startW = colWidth(c);
    resizingKey = c.key;
    startPointerDrag(
      e,
      (dx) => {
        colWidths[wk] = Math.max(MIN_COL_W, Math.round(startW + dx));
      },
      () => {
        resizingKey = "";
        if (colWidths[wk] !== undefined) {
          app.saveSettings({
            columnWidths: {
              ...(app.settings.columnWidths ?? {}),
              [wk]: colWidths[wk],
            },
          });
        }
      },
    );
  }

  function resetColWidth(e: MouseEvent, c: DisplayCol) {
    e.stopPropagation();
    const wk = widthKey(c);
    delete colWidths[wk];
    const nextWidths = { ...(app.settings.columnWidths ?? {}) };
    if (wk in nextWidths) {
      delete nextWidths[wk];
      app.saveSettings({ columnWidths: nextWidths });
    }
  }

  function startHeaderPointer(e: PointerEvent, c: DisplayCol) {
    if (e.button !== 0) return;
    if ((e.target as HTMLElement)?.closest(".col-resizer")) return;
    const startX = e.clientX;
    let moved = false;

    const move = (ev: PointerEvent) => {
      if (!moved && Math.abs(ev.clientX - startX) > 5) {
        moved = true;
        draggingKey = c.key;
      }
      if (!moved || !headerRowEl) return;
      const ths = Array.from(headerRowEl.querySelectorAll<HTMLTableCellElement>("th[data-col-key]"));
      let target = "";
      let after = false;
      for (const th of ths) {
        const k = th.dataset.colKey ?? "";
        const rect = th.getBoundingClientRect();
        if (ev.clientX >= rect.left && ev.clientX <= rect.right) {
          target = k;
          after = ev.clientX > rect.left + rect.width / 2;
          break;
        }
      }
      dropTargetKey = target && target !== c.key ? target : "";
      dropAfter = after;
    };

    const up = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      if (moved) {
        if (dropTargetKey && dropTargetKey !== c.key) {
          const cur = displayCols.filter((col) => col.key !== c.key);
          const idx = cur.findIndex((col) => col.key === dropTargetKey);
          if (idx !== -1) {
            cur.splice(dropAfter ? idx + 1 : idx, 0, c);
            app.saveSettings({
              columnOrders: {
                ...(app.settings.columnOrders ?? {}),
                [resScopeKey]: cur.map((col) => col.id),
              },
            });
          }
        }
        draggingKey = "";
        dropTargetKey = "";
      } else {
        sortBy(c.key);
      }
    };

    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
  }

  const view = $derived.by(() => {
    version; // re-run on row changes
    const q = filter.trim().toLowerCase();
    let list = [...rows.values()];
    if (q) {
      list = list.filter(
        (r) => r.name.toLowerCase().includes(q) || r.namespace.toLowerCase().includes(q) || r.cells.some((c) => c.toLowerCase().includes(q)),
      );
    }
    const dir = sortAsc ? 1 : -1;
    const key = sortKey;
    if (key === "cpu-usage" || key === "memory-usage") {
      podMetrics;
      nodeMetrics;
    }
    let cmp: (a: Row, b: Row) => number;
    if (key === "age") cmp = (a, b) => b.created.localeCompare(a.created);
    else if (key === "namespace") cmp = (a, b) => a.namespace.localeCompare(b.namespace) || a.name.localeCompare(b.name);
    else if (key === "cpu-usage") cmp = (a, b) => (usageFor(a)?.cpuMilli ?? 0) - (usageFor(b)?.cpuMilli ?? 0) || a.name.localeCompare(b.name);
    else if (key === "memory-usage") cmp = (a, b) => (usageFor(a)?.memoryBytes ?? 0) - (usageFor(b)?.memoryBytes ?? 0) || a.name.localeCompare(b.name);
    else if (key === "name" || key === "c0") cmp = (a, b) => compareCells(a.name, b.name) || a.namespace.localeCompare(b.namespace);
    else {
      const i = Number(key.slice(1));
      cmp = (a, b) => compareCells(a.cells[i] ?? "", b.cells[i] ?? "") || a.name.localeCompare(b.name);
    }
    list.sort((a, b) => dir * cmp(a, b));
    return list;
  });

  const hasExpandedMsgs = $derived(isEvent && Object.values(expandedMsgs).some(Boolean));
  const first = $derived(hasExpandedMsgs ? 0 : Math.max(0, Math.floor(scrollTop / ROW_H) - 10));
  const last = $derived(hasExpandedMsgs ? view.length : Math.min(view.length, Math.ceil((scrollTop + viewportH) / ROW_H) + 10));
  const visible = $derived(view.slice(first, last));

  function sortBy(key: string) {
    if (sortKey === key || (key === "c0" && sortKey === "name")) sortAsc = !sortAsc;
    else {
      sortKey = key;
      sortAsc = true;
    }
  }

  function select(r: Row) {
    if (!app.current) return;
    if (isSelected(r)) {
      app.closeSelection();
      return;
    }
    app.selectObject({ type: app.current, namespace: r.namespace, name: r.name });
  }

  function isSelected(r: Row) {
    const s = app.selection;
    return !!s && s.name === r.name && s.namespace === r.namespace;
  }

  function inferReplicas(r: Row): number {
    const dIdx = workloadColIdx.desiredIdx;
    if (dIdx >= 0 && /^\d+$/.test((r.cells[dIdx] ?? "").trim())) {
      return Number(r.cells[dIdx].trim());
    }
    const rIdx = workloadColIdx.readyIdx;
    if (rIdx >= 0) {
      const m = /^\d+\s*\/\s*(\d+)$/.exec((r.cells[rIdx] ?? "").trim());
      if (m) return Number(m[1]);
    }
    return 1;
  }

  function openContextMenu(e: MouseEvent, r: Row) {
    if (!app.current) return;
    e.preventDefault();
    focusedKey = r.key;
    const z = cssZoom();
    menu = { row: r, x: Math.round(e.clientX / z), y: Math.round(e.clientY / z) };
  }
</script>

{#snippet cellMeter(meter: ResourceMeter, maxPx: number)}
  {#if meter.showBar}
    <div class="cell-meter" style={`--text-w:${maxPx}px`}>
      <span class="cell-meter-text">{meter.usedText}</span>
      <div class="meter-track" title={meter.hoverText}>
        <div class="meter-clip">
          <div class={`meter-fill tone-bg-${meter.tone}`} style={`width:${meter.usedPct}%`}></div>
        </div>
        {#if meter.requestMarkPct !== null}
          <span class="meter-req-mark" class:warn={meter.requestMarkWarn} style={`left:${meter.requestMarkPct}%`}></span>
        {/if}
      </div>
    </div>
  {:else if meter.hasReqLimFallback}
    <span class="cell-meter-plain">
      {#if meter.reqPart}<span class="muted">Req</span> {meter.reqPart}{/if}{#if meter.reqPart && meter.limPart} <span class="muted">/</span> {/if}{#if meter.limPart}<span class="muted">Lim</span> {meter.limPart}{/if}
    </span>
  {:else}
    <span class="cell-meter-plain" class:muted={meter.plainText === "N/A"}>{meter.plainText}</span>
  {/if}
{/snippet}

<section class="table-pane" class:resizing={resizingKey !== ""} class:dragging={draggingKey !== ""}>
  <div class="toolbar">
    <h2>{app.current?.kind ?? "—"}</h2>
    <span class="count">{view.length}{filter ? ` / ${totalRows}` : ""}</span>
    <div class="filter-wrap">
      <input class="filter" placeholder="Filter…" bind:value={filter} />
      {#if filter}
        <button class="clear-btn" onclick={() => (filter = "")} title="Clear filter" aria-label="Clear filter">✕</button>
      {/if}
    </div>
  </div>

  <div
    class="grid-wrap"
    bind:this={gridEl}
    bind:clientHeight={viewportH}
    onscroll={(e) => {
      if (!active) return;
      scrollTop = e.currentTarget.scrollTop;
      savedScrollTop = scrollTop;
      if (menu) menu = null;
    }}
  >
    <table style={`width:${totalTableW}px`}>
      <colgroup>
        {#each displayCols as c (c.key)}
          <col style={`width:${colWidth(c)}px`} />
        {/each}
      </colgroup>
      <thead>
        <tr bind:this={headerRowEl}>
          {#each displayCols as c (c.key)}
            <th
              data-col-key={c.key}
              class:is-dragging={draggingKey === c.key}
              class:drop-before={dropTargetKey === c.key && !dropAfter}
              class:drop-after={dropTargetKey === c.key && dropAfter}
              onpointerdown={(e) => startHeaderPointer(e, c)}
            >
              <span class="th-label">
                {c.label}
                {#if sortKey === c.key || (c.key === "c0" && sortKey === "name")}<span class="arrow">{sortAsc ? "▲" : "▼"}</span>{/if}
              </span>
              <span
                class="col-resizer"
                class:active={resizingKey === c.key}
                role="separator"
                aria-orientation="vertical"
                onpointerdown={(e) => startColResize(e, c)}
                ondblclick={(e) => resetColWidth(e, c)}
              ></span>
            </th>
          {/each}
        </tr>
      </thead>
      <tbody>
        {#if first > 0}<tr class="spacer" style={`height:${first * ROW_H}px`}></tr>{/if}
        {#each visible as r (r.key)}
          {@const unready = unreadyWorkloadCells(curKindKey, r.cells, workloadColIdx)}
          {@const rowMsgExpanded = isEvent && !!expandedMsgs[r.key]}
          <tr
            class:selected={isSelected(r)}
            class:focused={focusedKey === r.key}
            class:row-expanded={rowMsgExpanded}
            onclick={() => (focusedKey = r.key)}
            ondblclick={() => {
              focusedKey = r.key;
              select(r);
            }}
            oncontextmenu={(e) => openContextMenu(e, r)}
          >
            {#each displayCols as c (c.key)}
              {#if c.meter}
                <td>{@render cellMeter(podMeterFor(r, c.meter), maxMeterPx[c.meter])}</td>
              {:else if c.eventCol === "message"}
                {@const v = c.get(r)}
                {@const canToggle = !!truncatedMsgs[r.key] || rowMsgExpanded}
                <td class="msg-col">
                  <div class="msg-cell">
                    <span
                      class="msg-cell-text"
                      class:expanded={rowMsgExpanded}
                      use:detectOverflow={r.key}
                    >{v}</span>
                    {#if canToggle}
                      <button
                        type="button"
                        class="msg-toggle"
                        class:active={rowMsgExpanded}
                        aria-expanded={rowMsgExpanded}
                        aria-label={rowMsgExpanded ? "Collapse message" : "Expand message"}
                        title={rowMsgExpanded ? "Collapse message" : "Expand message"}
                        onclick={(e) => {
                          e.stopPropagation();
                          toggleMsg(r.key);
                        }}
                        ondblclick={(e) => e.stopPropagation()}
                      >…</button>
                    {/if}
                  </div>
                </td>
              {:else}
                {@const v = c.get(r)}
                {@const isName = c.key === "c0" || c.key === "name"}
                {@const isYellow =
                  (isName && unready.name) ||
                  (c.id.toLowerCase() === "ready" && unready.ready) ||
                  (c.id.toLowerCase() === "completions" && unready.completions)}
                {@const evTone =
                  c.eventCol === "type"
                    ? eventTypeTone(v)
                    : c.eventCol === "reason"
                      ? eventReasonTone(v, eventTypeColIdx >= 0 ? (r.cells[eventTypeColIdx] ?? "") : "")
                      : ""}
                {@const statusTone = c.status ? toneFor(v) : ""}
                {@const boolLower = v.trim().toLowerCase()}
                {@const boolTone = boolLower === "true" ? "ok" : boolLower === "false" ? "bad" : ""}
                <td
                  class={`${statusTone ? `tone-${statusTone}` : ""}${evTone ? ` tone-${evTone}` : ""}${!statusTone && !evTone && boolTone ? ` tone-${boolTone}` : ""}${isYellow ? " tone-warn" : ""}`.trim()}
                  class:name-col={isName}
                  class:event-reason-col={c.eventCol === "reason"}
                >{v}</td>
              {/if}
            {/each}
          </tr>
        {/each}
        {#if last < view.length}<tr class="spacer" style={`height:${(view.length - last) * ROW_H}px`}></tr>{/if}
      </tbody>
    </table>
    {#if loading}
      <div class="table-loading"><MorphLoader label="Loading resources…" /></div>
    {:else if view.length === 0}
      <p class="empty">{filter ? "No matches" : hasError ? "Unable to load resources" : "No resources"}</p>
    {/if}
  </div>

  {#if menu && app.current}
    <RowContextMenu
      items={buildRowMenuItems(app.current, menu.row, inferReplicas)}
      x={menu.x}
      y={menu.y}
      onClose={() => (menu = null)}
    />
  {/if}
</section>

<style>
  .table-pane {
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
  }
  .table-pane.resizing {
    cursor: col-resize;
    user-select: none;
  }
  .table-pane.dragging {
    cursor: grabbing;
    user-select: none;
  }
  .toolbar {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 48px;
    padding: var(--space-2) var(--space-3);
  }
  h2 {
    margin: 0;
    font-size: 16px;
    color: var(--text-strong);
  }
  .count {
    color: var(--muted);
    font-size: 12px;
    font-variant-numeric: tabular-nums;
  }
  .filter-wrap {
    position: relative;
    display: flex;
    align-items: center;
    margin-left: auto;
  }
  .filter {
    width: 240px;
    height: var(--control-h);
    padding-right: var(--space-4);
  }
  .clear-btn {
    position: absolute;
    right: var(--space-1);
    min-height: 0;
    width: 20px;
    height: 20px;
    padding: 0;
    border: 0;
    background: transparent;
    color: var(--muted);
    font-size: 11px;
    line-height: 1;
  }
  .clear-btn:hover:not(:disabled) {
    color: var(--text-strong);
    background: var(--hover);
  }
  .grid-wrap {
    flex: 1;
    overflow: auto;
    min-height: 0;
    position: relative;
  }
  table {
    table-layout: fixed;
    min-width: 100%;
    border-collapse: collapse;
    font-size: 12.5px;
  }
  thead th {
    position: sticky;
    top: 0;
    z-index: 4;
    background: var(--bg);
    text-align: left;
    font-weight: 600;
    color: var(--muted);
    height: var(--control-h);
    padding: 0 var(--space-2);
    border-bottom: 1px solid var(--border);
    border-right: 1px solid var(--border-soft);
    cursor: grab;
    user-select: none;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: clip;
  }
  thead th:active {
    cursor: grabbing;
  }
  thead th.is-dragging {
    opacity: 0.55;
    background: var(--hover);
  }
  thead th.drop-before {
    box-shadow: inset 2px 0 0 var(--accent);
  }
  thead th.drop-after {
    box-shadow: inset -2px 0 0 var(--accent);
  }
  .th-label {
    display: block;
    overflow: hidden;
    text-overflow: clip;
    white-space: nowrap;
    padding-right: var(--space-1);
  }
  .col-resizer {
    position: absolute;
    top: 0;
    right: -3px;
    bottom: 0;
    width: 7px;
    cursor: col-resize;
    z-index: 5;
  }
  .col-resizer:hover,
  .col-resizer.active {
    background: var(--accent);
  }
  .arrow {
    font-size: 9px;
    margin-left: var(--space-1);
  }
  tbody tr {
    height: 32px;
    cursor: pointer;
    background: var(--bg);
  }
  tbody tr.row-expanded {
    height: auto;
  }
  tbody tr.row-expanded td {
    vertical-align: top;
    padding-top: 6px;
    padding-bottom: 6px;
  }
  tbody tr:not(.spacer):hover {
    background: var(--hover);
  }
  tbody tr.focused,
  tbody tr.selected {
    background: var(--selected);
  }
  td {
    position: relative;
    background: inherit;
    padding: 0 var(--space-2);
    border-bottom: 1px solid var(--border-soft);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: clip;
  }
  td.event-reason-col {
    font-family: var(--mono);
    font-weight: 500;
  }
  td.msg-col {
    padding-right: var(--space-1);
  }
  .msg-cell {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    min-width: 0;
  }
  tbody tr.row-expanded .msg-cell {
    align-items: flex-start;
  }
  .msg-cell-text {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: clip;
    white-space: nowrap;
  }
  .msg-cell-text.expanded {
    white-space: normal;
    word-break: break-word;
    user-select: text;
    -webkit-user-select: text;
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
  td.name-col {
    color: var(--text-strong);
  }
  td.name-col.tone-warn {
    color: var(--warn);
  }
  .cell-meter {
    display: grid;
    grid-template-columns: var(--text-w, auto) minmax(48px, 1fr);
    align-items: center;
    gap: var(--space-2);
  }
  .cell-meter-text,
  .cell-meter-plain {
    font-family: var(--sans);
    font-size: 12px;
    font-variant-numeric: tabular-nums;
    color: var(--text);
    white-space: nowrap;
  }
  .cell-meter-plain.muted,
  .cell-meter-plain .muted {
    color: var(--muted);
  }
  .cell-meter-text {
    text-align: left;
  }
  .empty {
    text-align: center;
    color: var(--muted);
    margin-top: var(--space-6);
  }
  .table-loading {
    position: absolute;
    inset: var(--control-h) 0 0 0;
    display: flex;
    align-items: center;
    justify-content: center;
    pointer-events: none;
  }
</style>
