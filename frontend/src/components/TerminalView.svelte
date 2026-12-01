<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { Terminal } from "@xterm/xterm";
  import { FitAddon } from "@xterm/addon-fit";
  import "@xterm/xterm/css/xterm.css";
  import { Exec, Kube, newStreamId, on, topics, errorMessage, type ContainerInfo, type ExecEvent } from "../lib/api";
  import { app, type DockStatus } from "../lib/store.svelte";
  import Select from "./Select.svelte";

  let {
    context,
    namespace,
    pod,
    initialContainer = "",
    onStatus,
  }: {
    context: string;
    namespace: string;
    pod: string;
    initialContainer?: string;
    onStatus?: (s: DockStatus) => void;
  } = $props();

  let containers = $state<ContainerInfo[]>([]);
  let container = $state(untrack(() => initialContainer));
  let shell = $state("");
  let exited = $state(false);
  let lastExecErr = "";
  let reconnectNonce = $state(0);
  let hostEl: HTMLDivElement | undefined = $state();

  function reportExecError(err: unknown) {
    const msg = errorMessage(err);
    if (msg && msg !== lastExecErr) {
      lastExecErr = msg;
      app.toast(msg, "error", { key: `exec:${context}:${namespace}:${pod}:${container}` });
    }
  }

  let term: Terminal | null = null;
  let fit: FitAddon | null = null;
  let activeSession = "";

  onMount(() => {
    const t = new Terminal({
      cursorBlink: true,
      fontSize: 13,
      fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
      theme: { background: "#0f1117", foreground: "#e6edf3" },
    });
    const f = new FitAddon();
    t.loadAddon(f);
    if (hostEl) t.open(hostEl);
    f.fit();
    term = t;
    fit = f;

    t.onData((data) => {
      if (activeSession && !exited) Exec.Write(activeSession, data);
    });
    t.onResize(({ cols, rows }) => {
      if (activeSession && !exited) Exec.Resize(activeSession, cols, rows);
    });

    const ro = new ResizeObserver(() => f.fit());
    if (hostEl) ro.observe(hostEl);

    Kube.PodContainers(context, namespace, pod)
      .then((cs) => {
        containers = cs ?? [];
        if (!container || !containers.some((c) => c.name === container)) {
          container = containers.find((c) => c.type === "main")?.name ?? containers[0]?.name ?? "";
        }
      })
      .catch((e) => {
        reportExecError(e);
        onStatus?.("disconnected");
      });

    return () => {
      ro.disconnect();
      t.dispose();
    };
  });

  $effect(() => {
    const ctx = context,
      ns = namespace,
      p = pod,
      c = container,
      sh = shell;
    reconnectNonce;
    if (!c || !term) return;
    untrack(() => {
      exited = false;
      lastExecErr = "";
      onStatus?.("connecting");
    });
    term.reset();
    fit?.fit();

    const id = newStreamId();
    activeSession = id;
    const off = on<ExecEvent>(topics.exec(id), (ev) => {
      if (ev.connected) {
        lastExecErr = "";
        onStatus?.("connected");
      }
      if (ev.data) {
        onStatus?.("connected");
        const bin = atob(ev.data);
        const bytes = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
        term?.write(bytes);
      }
      if (ev.error) {
        reportExecError(ev.error);
        onStatus?.("disconnected");
      }
      if (ev.exited) {
        exited = true;
        onStatus?.("disconnected");
        term?.writeln("\r\n\x1b[90m[session ended]\x1b[0m");
      }
    });
    const cmd = sh ? [sh] : [];
    Exec.Start(ctx, ns, p, c, cmd, term.cols || 80, term.rows || 24, id)
      .then(() => term?.focus())
      .catch((e) => {
        reportExecError(e);
        exited = true;
        onStatus?.("disconnected");
      });
    return () => {
      off();
      Exec.Close(id);
      if (activeSession === id) activeSession = "";
    };
  });
</script>

<div class="term-pane">
  <div class="bar">
    <label>
      Container
      <Select
        ariaLabel="Container"
        bind:value={container}
        options={containers.map((c) => ({ value: c.name, label: `${c.name}${c.type !== "main" ? ` (${c.type})` : ""}` }))}
      />
    </label>
    <label>
      Shell
      <Select
        ariaLabel="Shell"
        bind:value={shell}
        options={[
          { value: "", label: "auto (bash / sh)" },
          { value: "/bin/bash", label: "/bin/bash" },
          { value: "/bin/sh", label: "/bin/sh" },
          { value: "/bin/ash", label: "/bin/ash" },
        ]}
      />
    </label>
    <button onclick={() => reconnectNonce++} title="Reconnect interactive shell session">Reconnect</button>
    {#if exited}<span class="pill">exited</span>{/if}
  </div>
  <div class="host" bind:this={hostEl}></div>
</div>

<style>
  .term-pane {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
  }
  .bar {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
    border-bottom: 1px solid var(--border);
    font-size: 12px;
    color: var(--muted);
  }
  .bar label {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
  }
  .host {
    flex: 1;
    min-height: 0;
    padding: var(--space-1) var(--space-2);
    background: #0f1117;
  }
</style>
