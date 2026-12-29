import type { Column, ContainerMetrics, Row } from "./api";
import {
  buildCrdSpecRows,
  buildCustomResourceDefinitionRows,
  buildSelectorGroups,
  createKvBuilder,
  type KV,
  type SelectorChip,
  type SelectorGroup,
} from "./crdSpecs.ts";
import { buildResourceMeter, isPlainObject, toneFor, type ResourceMeter } from "./format.ts";

export { buildSelectorGroups, type KV, type SelectorChip, type SelectorGroup };

export interface ContainerSummary {
  name: string;
  role: string;
  image: string;
  ports: string;
  state: string;
  tone: string;
  restarts?: number;
  cpu: ResourceMeter;
  memory: ResourceMeter;
}

function formatLabelSelector(sel: unknown): string {
  if (!isPlainObject(sel)) return "";
  const parts: string[] = [];
  if (isPlainObject(sel.matchLabels)) {
    for (const [k, v] of Object.entries(sel.matchLabels)) {
      parts.push(`${k}=${v}`);
    }
  }
  if (Array.isArray(sel.matchExpressions)) {
    for (const e of sel.matchExpressions) {
      if (!isPlainObject(e) || !e.key) continue;
      const vals = Array.isArray(e.values) && e.values.length ? ` (${e.values.join(",")})` : "";
      parts.push(`${e.key} ${e.operator ?? "In"}${vals}`);
    }
  }
  return parts.join(", ");
}

function formatNodeSelectorTerms(terms: unknown): string {
  if (!Array.isArray(terms)) return "";
  return terms
    .map((term) => {
      if (!isPlainObject(term)) return "";
      const exprs = [
        ...(Array.isArray(term.matchExpressions) ? term.matchExpressions : []),
        ...(Array.isArray(term.matchFields) ? term.matchFields : []),
      ]
        .filter((e) => isPlainObject(e) && e.key)
        .map((e) => {
          const vals = Array.isArray(e.values) && e.values.length ? ` (${e.values.join(",")})` : "";
          return `${e.key} ${e.operator ?? "In"}${vals}`;
        });
      return exprs.join(" & ");
    })
    .filter(Boolean)
    .join(" | ");
}

function formatToleration(t: unknown): string {
  if (!isPlainObject(t)) return "";
  const key = t.key ? String(t.key) : "*";
  const op = String(t.operator ?? (t.value !== undefined ? "Equal" : "Exists"));
  const head = op === "Exists" ? (t.key ? `${key} (Exists)` : "* (Exists)") : `${key}=${t.value ?? ""}`;
  const effect = t.effect ? `:${t.effect}` : "";
  const ttl = t.tolerationSeconds !== undefined ? ` (${t.tolerationSeconds}s)` : "";
  return `${head}${effect}${ttl}`;
}

function formatAffinity(aff: unknown): string[] {
  if (!isPlainObject(aff)) return [];
  const out: string[] = [];
  const na = aff.nodeAffinity;
  if (isPlainObject(na)) {
    const reqSpec = na.requiredDuringSchedulingIgnoredDuringExecution;
    const req = isPlainObject(reqSpec) ? formatNodeSelectorTerms(reqSpec.nodeSelectorTerms) : "";
    if (req) out.push(`node required: ${req}`);
    if (Array.isArray(na.preferredDuringSchedulingIgnoredDuringExecution)) {
      for (const p of na.preferredDuringSchedulingIgnoredDuringExecution) {
        if (!isPlainObject(p)) continue;
        const pref = formatNodeSelectorTerms(p.preference ? [p.preference] : []);
        if (pref) out.push(`node preferred(${p.weight ?? "?"}): ${pref}`);
      }
    }
  }
  const addPodAffinity = (label: string, sec: unknown) => {
    if (!isPlainObject(sec)) return;
    if (Array.isArray(sec.requiredDuringSchedulingIgnoredDuringExecution)) {
      for (const t of sec.requiredDuringSchedulingIgnoredDuringExecution) {
        if (!isPlainObject(t)) continue;
        const sel = formatLabelSelector(t.labelSelector);
        out.push(`${label} required (topo=${t.topologyKey ?? "?"}${sel ? `, ${sel}` : ""})`);
      }
    }
    if (Array.isArray(sec.preferredDuringSchedulingIgnoredDuringExecution)) {
      for (const p of sec.preferredDuringSchedulingIgnoredDuringExecution) {
        if (!isPlainObject(p) || !isPlainObject(p.podAffinityTerm)) continue;
        const t = p.podAffinityTerm;
        const sel = formatLabelSelector(t.labelSelector);
        out.push(`${label} preferred(${p.weight ?? "?"}) (topo=${t.topologyKey ?? "?"}${sel ? `, ${sel}` : ""})`);
      }
    }
  };
  addPodAffinity("pod", aff.podAffinity);
  addPodAffinity("anti-pod", aff.podAntiAffinity);
  return out;
}

/** Build YAML-like indented sections for Ingress `spec` and `status` matching HTTPRoute style. */
export function buildIngressSections(obj: Record<string, any> | null): HttpRouteSection[] {
  if (!obj) return [];
  const spec = isPlainObject(obj.spec) ? obj.spec : {};
  const status = isPlainObject(obj.status) ? obj.status : {};
  const sections: HttpRouteSection[] = [];

  if (spec.ingressClassName) {
    sections.push({
      id: "ingressClass",
      title: "Ingress class",
      entries: [{ id: "ic-0", name: String(spec.ingressClassName), fields: [] }],
    });
  }
  if (Array.isArray(spec.tls) && spec.tls.length > 0) {
    sections.push({
      id: "tls",
      title: "TLS",
      entries: spec.tls.filter(isPlainObject).map((t, i) => ({
        id: `tls-${i}`,
        name: String(t.secretName ?? (Array.isArray(t.hosts) ? t.hosts[0] : undefined) ?? `tls-${i + 1}`),
        fields: buildGenericRouteFields(t),
      })),
    });
  }
  if (Array.isArray(spec.rules) && spec.rules.length > 0) {
    sections.push({
      id: "rules",
      title: "Rules",
      entries: spec.rules.filter(isPlainObject).map((rule, i) => ({
        id: `rule-${i}`,
        name: String(rule.host ?? "*"),
        fields: buildGenericRouteFields(rule),
      })),
    });
  }
  if (isPlainObject(spec.defaultBackend)) {
    const svc = isPlainObject(spec.defaultBackend.service) ? spec.defaultBackend.service : null;
    sections.push({
      id: "defaultBackend",
      title: "Default backend",
      entries: [
        {
          id: "db-0",
          name: String(svc?.name ?? "default"),
          fields: buildGenericRouteFields(spec.defaultBackend),
        },
      ],
    });
  }
  const lb = isPlainObject(status.loadBalancer) ? status.loadBalancer : {};
  if (Array.isArray(lb.ingress) && lb.ingress.length > 0) {
    sections.push({
      id: "loadBalancer",
      title: "Status / Load balancer",
      entries: lb.ingress.filter(isPlainObject).map((ing, i) => ({
        id: `lb-${i}`,
        name: String(ing.ip ?? ing.hostname ?? `ingress-${i + 1}`),
        fields: buildGenericRouteFields(ing),
      })),
    });
  }
  return sections;
}

function formatTopologySpread(constraints: unknown): string[] {
  if (!Array.isArray(constraints)) return [];
  return constraints
    .filter(isPlainObject)
    .map((c) => {
      const sel = formatLabelSelector(c.labelSelector);
      const skew = c.maxSkew !== undefined ? `maxSkew=${c.maxSkew} ` : "";
      const when = c.whenUnsatisfiable ? ` (${c.whenUnsatisfiable})` : "";
      return `${skew}${c.topologyKey ?? "?"}${when}${sel ? ` [${sel}]` : ""}`;
    });
}

function formatPodSecurityContext(sc: unknown): string {
  if (!isPlainObject(sc)) return "";
  const parts: string[] = [];
  if (sc.runAsNonRoot !== undefined) parts.push(`runAsNonRoot=${sc.runAsNonRoot}`);
  if (sc.runAsUser !== undefined) parts.push(`runAsUser=${sc.runAsUser}`);
  if (sc.runAsGroup !== undefined) parts.push(`runAsGroup=${sc.runAsGroup}`);
  if (sc.fsGroup !== undefined) parts.push(`fsGroup=${sc.fsGroup}`);
  if (isPlainObject(sc.seccompProfile) && sc.seccompProfile.type) {
    parts.push(`seccomp=${sc.seccompProfile.type}`);
  }
  if (Array.isArray(sc.supplementalGroups) && sc.supplementalGroups.length) {
    parts.push(`supplementalGroups=[${sc.supplementalGroups.join(",")}]`);
  }
  return parts.join(", ");
}

function formatVolumes(vols: unknown): string[] {
  if (!Array.isArray(vols)) return [];
  return vols
    .filter((v) => isPlainObject(v) && v.name)
    .map((v) => {
      if (isPlainObject(v.configMap)) return `${v.name} (cm:${v.configMap.name ?? "?"})`;
      if (isPlainObject(v.secret)) return `${v.name} (secret:${v.secret.secretName ?? "?"})`;
      if (isPlainObject(v.persistentVolumeClaim)) return `${v.name} (pvc:${v.persistentVolumeClaim.claimName ?? "?"})`;
      if (isPlainObject(v.emptyDir)) return `${v.name} (emptyDir${v.emptyDir.medium ? `:${v.emptyDir.medium}` : ""})`;
      if (isPlainObject(v.hostPath)) return `${v.name} (hostPath:${v.hostPath.path ?? "?"})`;
      const srcKey = Object.keys(v).find((k) => k !== "name");
      return srcKey ? `${v.name} (${srcKey})` : String(v.name);
    });
}

function appendPodTemplateSpecRows(b: ReturnType<typeof createKvBuilder>, podSpec: Record<string, any> | null) {
  if (!isPlainObject(podSpec)) return;
  const add = b.add;
  if (!b.hasLabel("Service account")) {
    add("Service account", podSpec.serviceAccountName ?? podSpec.serviceAccount, { mono: true, copy: true });
  }
  if (!b.hasLabel("Restart policy")) add("Restart policy", podSpec.restartPolicy);
  if (!b.hasLabel("Priority class")) add("Priority class", podSpec.priorityClassName, { mono: true });
  add("Runtime class", podSpec.runtimeClassName, { mono: true });
  add("Scheduler", podSpec.schedulerName, { mono: true });
  add("DNS policy", podSpec.dnsPolicy);
  if (podSpec.terminationGracePeriodSeconds !== undefined) {
    add("Termination grace", `${podSpec.terminationGracePeriodSeconds}s`);
  }
  const hostFlags = [
    podSpec.hostNetwork ? "hostNetwork" : "",
    podSpec.hostPID ? "hostPID" : "",
    podSpec.hostIPC ? "hostIPC" : "",
  ].filter(Boolean);
  if (hostFlags.length) {
    add("Host access", hostFlags.join("\n"), { tone: "warn", mono: true });
  }
  add("Security context", formatPodSecurityContext(podSpec.securityContext), { mono: true });
  if (Array.isArray(podSpec.imagePullSecrets) && podSpec.imagePullSecrets.length) {
    b.addList(
      "Image pull secrets",
      podSpec.imagePullSecrets.map((s: any) => String(s?.name ?? "")).filter(Boolean),
      { mono: true, copy: true },
    );
  }
  if (isPlainObject(podSpec.nodeSelector)) {
    const pairs = Object.entries(podSpec.nodeSelector).map(([k, v]) => `${k}=${v}`);
    b.addList("Node selector", pairs, { mono: true, copy: true });
  }
  if (Array.isArray(podSpec.tolerations) && podSpec.tolerations.length) {
    b.addList("Tolerations", podSpec.tolerations.map(formatToleration), { mono: true, separator: "\n" });
  }
  const aff = formatAffinity(podSpec.affinity);
  if (aff.length) {
    b.addList("Affinity", aff, { mono: true, separator: "\n" });
  }
  const spread = formatTopologySpread(podSpec.topologySpreadConstraints);
  if (spread.length) {
    b.addList("Topology spread", spread, { mono: true, separator: "\n" });
  }
  const vols = formatVolumes(podSpec.volumes);
  if (vols.length) {
    b.addList("Volumes", vols, { mono: true, separator: "\n" });
  }
}

/** Build Overview "Specification & status" rows for a Kubernetes object. */
export function buildSpecRows(kind: string, obj: Record<string, any> | null): KV[] {
  if (!obj) return [];
  const spec = (obj.spec ?? {}) as Record<string, any>;
  const status = (obj.status ?? {}) as Record<string, any>;
  const b = createKvBuilder();
  const add = b.add;

  if (kind === "Deployment" || kind === "StatefulSet" || kind === "ReplicaSet") {
    const desired = spec.replicas ?? 1;
    const ready = status.readyReplicas ?? 0;
    const updated = status.updatedReplicas ?? 0;
    const available = status.availableReplicas ?? status.currentReplicas ?? 0;
    const availLabel = kind === "StatefulSet" && status.availableReplicas === undefined ? "current" : "available";
    add("Replicas", `${ready}/${desired} ready (${updated} updated, ${available} ${availLabel})`, {
      tone: ready === desired ? "ok" : "warn",
    });
    if (spec.paused) add("Paused", "Yes", { tone: "warn" });
    add("Strategy", spec.strategy?.type ?? spec.updateStrategy?.type);
    const ru = spec.strategy?.rollingUpdate ?? spec.updateStrategy?.rollingUpdate;
    if (isPlainObject(ru)) {
      const parts = [
        ru.maxSurge !== undefined ? `maxSurge=${ru.maxSurge}` : "",
        ru.maxUnavailable !== undefined ? `maxUnavailable=${ru.maxUnavailable}` : "",
        ru.partition !== undefined ? `partition=${ru.partition}` : "",
      ].filter(Boolean);
      if (parts.length) add("Rolling update", parts.join(", "), { mono: true });
    }
    add("Service name", spec.serviceName, { mono: true, copy: true });
    add("Pod management", spec.podManagementPolicy);
    add("Min ready seconds", spec.minReadySeconds);
    if (spec.progressDeadlineSeconds !== undefined) add("Progress deadline", `${spec.progressDeadlineSeconds}s`);
    add("Revision history limit", spec.revisionHistoryLimit);
    appendPodTemplateSpecRows(b, spec.template?.spec);
  } else if (kind === "DaemonSet") {
    const desired = status.desiredNumberScheduled ?? 0;
    const current = status.currentNumberScheduled ?? 0;
    const ready = status.numberReady ?? 0;
    const updated = status.updatedNumberScheduled ?? 0;
    const available = status.numberAvailable ?? 0;
    add("Pods scheduled", `${ready}/${desired} ready (${current} current, ${updated} updated, ${available} available)`, {
      tone: ready === desired && desired > 0 ? "ok" : "warn",
    });
    add("Update strategy", spec.updateStrategy?.type);
    const ru = spec.updateStrategy?.rollingUpdate;
    if (isPlainObject(ru)) {
      const parts = [
        ru.maxUnavailable !== undefined ? `maxUnavailable=${ru.maxUnavailable}` : "",
        ru.maxSurge !== undefined ? `maxSurge=${ru.maxSurge}` : "",
      ].filter(Boolean);
      if (parts.length) add("Rolling update", parts.join(", "), { mono: true });
    }
    add("Min ready seconds", spec.minReadySeconds);
    add("Revision history limit", spec.revisionHistoryLimit);
    appendPodTemplateSpecRows(b, spec.template?.spec);
  } else if (kind === "Pod") {
    add("Phase", status.phase, { tone: toneFor(status.phase ?? "") });
    add("Reason", status.reason);
    add("QoS class", status.qosClass);
    add("Node", spec.nodeName, {
      mono: true,
      copy: true,
      link: spec.nodeName ? { kind: "Node", name: String(spec.nodeName) } : undefined,
    });
    add("Pod IP", status.podIP, { mono: true, copy: true });
    add("Host IP", status.hostIP, { mono: true, copy: true });
    add("Service account", spec.serviceAccountName, { mono: true, copy: true });
    add("Restart policy", spec.restartPolicy);
    add("Priority class", spec.priorityClassName, { mono: true });
    appendPodTemplateSpecRows(b, spec);
  } else if (kind === "Service") {
    add("Type", spec.type);
    add("Cluster IP", spec.clusterIP, { mono: true, copy: true });
    if (Array.isArray(spec.externalIPs) && spec.externalIPs.length) {
      add("External IPs", spec.externalIPs.join("\n"), { mono: true, copy: true });
    }
    const lbIng = status.loadBalancer?.ingress;
    if (Array.isArray(lbIng) && lbIng.length) {
      add(
        "LoadBalancer ingress",
        lbIng.map((i: any) => i.ip || i.hostname).filter(Boolean).join("\n"),
        { mono: true, copy: true },
      );
    }
    add("Session affinity", spec.sessionAffinity);
    add("External traffic policy", spec.externalTrafficPolicy);
    if (Array.isArray(spec.ports) && spec.ports.length) {
      add(
        "Ports",
        spec.ports
          .map((p: any) => `${p.name ? p.name + ":" : ""}${p.port}${p.nodePort ? ":" + p.nodePort : ""} -> ${p.targetPort ?? p.port}/${p.protocol ?? "TCP"}`)
          .join("\n"),
        { mono: true },
      );
    }
  } else if (kind === "Ingress") {
    add("Ingress class", spec.ingressClassName, { mono: true, copy: true });
    if (Array.isArray(spec.rules) && spec.rules.length) {
      const rules = spec.rules.flatMap((r: any) =>
        (r.http?.paths ?? []).map(
          (p: any) =>
            `${r.host || "*"}${p.path || "/"} -> ${p.backend?.service?.name ?? "?"}:${p.backend?.service?.port?.number ?? p.backend?.service?.port?.name ?? "?"}`,
        ),
      );
      add("Rules", rules.join("; "), { mono: true, copy: true });
    }
  } else if (kind === "Job" || kind === "CronJob") {
    const jobSpec = (kind === "CronJob" ? (spec.jobTemplate?.spec ?? {}) : spec) as Record<string, any>;
    add("Schedule", spec.schedule, { mono: true, copy: true });
    add("Timezone", spec.timeZone, { mono: true });
    if (spec.suspend !== undefined) add("Suspend", String(spec.suspend));
    add("Concurrency policy", spec.concurrencyPolicy);
    if (spec.startingDeadlineSeconds !== undefined) add("Starting deadline", `${spec.startingDeadlineSeconds}s`);
    if (kind === "CronJob" && (spec.successfulJobsHistoryLimit !== undefined || spec.failedJobsHistoryLimit !== undefined)) {
      add(
        "History limit",
        `success=${spec.successfulJobsHistoryLimit ?? "—"}, failed=${spec.failedJobsHistoryLimit ?? "—"}`,
        { mono: true },
      );
    }
    add("Completions", jobSpec.completions);
    add("Parallelism", jobSpec.parallelism);
    add("Completion mode", jobSpec.completionMode);
    add("Backoff limit", jobSpec.backoffLimit);
    if (jobSpec.activeDeadlineSeconds !== undefined) add("Active deadline", `${jobSpec.activeDeadlineSeconds}s`);
    if (jobSpec.ttlSecondsAfterFinished !== undefined) add("TTL after finished", `${jobSpec.ttlSecondsAfterFinished}s`);
    if (status.active !== undefined || status.succeeded !== undefined || status.failed !== undefined) {
      add("Job status", `active=${status.active ?? 0}, succeeded=${status.succeeded ?? 0}, failed=${status.failed ?? 0}`);
    }
    add("Last schedule", status.lastScheduleTime);
    add("Last successful", status.lastSuccessfulTime);
    appendPodTemplateSpecRows(b, jobSpec.template?.spec);
  } else if (kind === "PersistentVolumeClaim" || kind === "PersistentVolume") {
    add("Phase", status.phase, { tone: toneFor(status.phase ?? "") });
    add("Storage class", spec.storageClassName, { mono: true, copy: true });
    if (Array.isArray(spec.accessModes)) add("Access modes", spec.accessModes.join("\n"));
    add("Capacity", status.capacity?.storage ?? spec.capacity?.storage ?? spec.resources?.requests?.storage, { mono: true });
    add("Volume name", spec.volumeName, { mono: true, copy: true });
    add("Volume mode", spec.volumeMode);
    add("Reclaim policy", spec.persistentVolumeReclaimPolicy);
  } else if (kind === "Node") {
    const info = status.nodeInfo ?? {};
    add("Kubelet", info.kubeletVersion, { mono: true, copy: true });
    add("OS / Arch", info.osImage ? `${info.osImage} (${info.architecture ?? ""})` : "");
    add("Kernel", info.kernelVersion, { mono: true });
    add("Runtime", info.containerRuntimeVersion, { mono: true });
    if (spec.unschedulable) add("Schedulable", "No (cordoned)", { tone: "warn" });
    if (Array.isArray(status.addresses)) {
      add(
        "Addresses",
        status.addresses.map((a: any) => `${a.type}=${a.address}`).join("\n"),
        { mono: true, copy: true },
      );
    }
    if (status.allocatable) {
      add(
        "Allocatable",
        `cpu=${status.allocatable.cpu ?? "?"}, memory=${status.allocatable.memory ?? "?"}, pods=${status.allocatable.pods ?? "?"}`,
        { mono: true },
      );
    }
  } else if (kind === "ConfigMap" || kind === "Secret") {
    add("Type", obj.type, { mono: true });
    if (obj.immutable !== undefined) add("Immutable", String(obj.immutable));
  } else if (kind === "CustomResourceDefinition") {
    buildCustomResourceDefinitionRows(b, spec, status);
  } else {
    buildCrdSpecRows(b, obj, spec, status);
  }

  return b.build();
}

/** Extract label selector entries from spec.selector (matchLabels or flat map). */
export function buildSelectorEntries(obj: Record<string, any> | null): [string, string][] {
  const spec = (obj?.spec ?? {}) as Record<string, any>;
  const selMap = spec.selector?.matchLabels ?? (typeof spec.selector === "object" && !Array.isArray(spec.selector) ? spec.selector : null);
  if (!selMap) return [];
  return Object.entries(selMap as Record<string, string>).filter(([, v]) => typeof v === "string");
}

/** Build container summaries with runtime state and CPU/memory resource meters. */
export function buildContainersList(
  kind: string,
  obj: Record<string, any> | null,
  metrics: Record<string, ContainerMetrics>,
  metricsAvailable = true,
  disconnected = false,
): ContainerSummary[] {
  const spec = (obj?.spec ?? {}) as Record<string, any>;
  const status = (obj?.status ?? {}) as Record<string, any>;
  const podSpec = spec.template?.spec ?? (kind === "Pod" ? spec : null);
  if (!podSpec) return [];

  const statuses = new Map<string, any>();
  for (const st of [...(status.initContainerStatuses ?? []), ...(status.containerStatuses ?? [])]) {
    if (st?.name) statuses.set(st.name, st);
  }

  const formatContainer = (c: any, role: string): ContainerSummary => {
    const st = statuses.get(c.name);
    let state = "";
    let tone = "muted";
    if (st) {
      if (st.state?.running) {
        state = st.ready ? "Running (Ready)" : "Running (NotReady)";
        tone = st.ready ? "ok" : "warn";
      } else if (st.state?.waiting) {
        state = `Waiting: ${st.state.waiting.reason ?? "Pending"}`;
        tone = toneFor(st.state.waiting.reason ?? "Pending");
      } else if (st.state?.terminated) {
        state = `Terminated: ${st.state.terminated.reason ?? `exit ${st.state.terminated.exitCode ?? 0}`}`;
        tone = st.state.terminated.exitCode === 0 ? "muted" : "bad";
      }
    }
    const ports = Array.isArray(c.ports)
      ? c.ports.map((p: any) => `${p.name ? p.name + ":" : ""}${p.containerPort}/${p.protocol ?? "TCP"}`).join(", ")
      : "";
    const req = c.resources?.requests ?? {};
    const lim = c.resources?.limits ?? {};
    const usage = metrics[c.name];
    const cpu = buildResourceMeter("cpu", usage ? usage.cpuMilli : null, req.cpu, lim.cpu, metricsAvailable, disconnected);
    const memory = buildResourceMeter("memory", usage ? usage.memoryBytes : null, req.memory, lim.memory, metricsAvailable, disconnected);

    return {
      name: c.name,
      role,
      image: c.image ?? "",
      ports,
      state,
      tone,
      restarts: st?.restartCount,
      cpu,
      memory,
    };
  };

  const out: ContainerSummary[] = [];
  for (const c of podSpec.initContainers ?? []) out.push(formatContainer(c, "init"));
  for (const c of podSpec.containers ?? []) out.push(formatContainer(c, "main"));
  return out;
}

export interface HttpRouteField {
  key: string;
  value?: string;
  mono?: boolean;
  tone?: string;
  listItem?: boolean;
  children?: HttpRouteField[];
}

export interface HttpRouteEntry {
  id: string;
  name: string;
  summary?: string;
  fields: HttpRouteField[];
}

export interface HttpRouteSection {
  id: string;
  title: string;
  entries: HttpRouteEntry[];
}

export interface HttpRouteResolvedService {
  key: string;
  name: string;
  namespace: string;
  port: string;
  weight: string;
}

function buildGenericRouteFields(obj: Record<string, unknown>, depth = 0): HttpRouteField[] {
  if (depth > 8) return [];
  const fields: HttpRouteField[] = [];
  for (const [k, v] of Object.entries(obj)) {
    if (v === undefined || v === null || v === "" || k === "openAPIV3Schema") continue;
    if (typeof v === "string" || typeof v === "number" || typeof v === "boolean") {
      fields.push({
        key: k,
        value: String(v),
        mono: true,
        tone: k === "status" ? toneFor(String(v)) : undefined,
      });
    } else if (Array.isArray(v)) {
      if (v.length === 0) continue;
      const children: HttpRouteField[] = v
        .map((item): HttpRouteField | null => {
          if (typeof item === "string" || typeof item === "number" || typeof item === "boolean") {
            return { key: "", value: String(item), mono: true, listItem: true };
          }
          if (isPlainObject(item)) {
            const sub = buildGenericRouteFields(item, depth + 1);
            if (sub.length === 0) return null;
            return { key: "", children: sub, listItem: true };
          }
          return null;
        })
        .filter((x): x is HttpRouteField => x !== null);
      if (children.length) fields.push({ key: k, children });
    } else if (isPlainObject(v)) {
      const children = buildGenericRouteFields(v, depth + 1);
      if (children.length) fields.push({ key: k, children });
    }
  }
  return fields;
}

const SKIP_OBJECT_TOP_KEYS = new Set(["apiVersion", "kind", "metadata", "data", "binaryData", "stringData"]);

function entryLabelForObject(item: Record<string, unknown>, idx: number): string {
  for (const k of ["name", "hostname", "host", "type", "address", "ip", "cidr", "sectionName"]) {
    if (typeof item[k] === "string" && item[k]) return String(item[k]);
  }
  if (isPlainObject(item.parentRef) && typeof item.parentRef.name === "string" && item.parentRef.name) {
    return item.parentRef.name;
  }
  if (typeof item.controllerName === "string" && item.controllerName) return item.controllerName;
  return `Item ${idx + 1}`;
}

/** Build YAML-like indented sections for any Kubernetes object (`spec`, `status`, etc.). */
export function buildGenericObjectSections(obj: Record<string, any> | null): HttpRouteSection[] {
  if (!obj) return [];
  const sections: HttpRouteSection[] = [];

  const addContainerSection = (prefix: string, container: Record<string, unknown>) => {
    const scalarFields: HttpRouteField[] = [];
    for (const [k, v] of Object.entries(container)) {
      if (v === undefined || v === null || v === "" || k === "openAPIV3Schema" || k === "conditions") continue;
      if (typeof v === "string" || typeof v === "number" || typeof v === "boolean") {
        scalarFields.push({
          key: k,
          value: String(v),
          mono: true,
          tone: k === "status" ? toneFor(String(v)) : undefined,
        });
      } else if (Array.isArray(v)) {
        if (v.length === 0) continue;
        const entries: HttpRouteEntry[] = [];
        v.forEach((item, idx) => {
          if (typeof item === "string" || typeof item === "number" || typeof item === "boolean") {
            entries.push({ id: `${prefix}-${k}-${idx}`, name: String(item), fields: [] });
          } else if (isPlainObject(item)) {
            entries.push({
              id: `${prefix}-${k}-${idx}`,
              name: entryLabelForObject(item, idx),
              fields: buildGenericRouteFields(item),
            });
          }
        });
        if (entries.length) {
          const titleBase = k.replace(/([a-z0-9])([A-Z])/g, "$1 $2");
          const title = prefix === "spec"
            ? titleBase.charAt(0).toUpperCase() + titleBase.slice(1).toLowerCase()
            : `${prefix.charAt(0).toUpperCase() + prefix.slice(1)} / ${titleBase.charAt(0).toUpperCase() + titleBase.slice(1).toLowerCase()}`;
          sections.push({ id: `${prefix}-${k}`, title, entries });
        }
      } else if (isPlainObject(v)) {
        const fields = buildGenericRouteFields(v);
        if (fields.length === 0) continue;
        const titleBase = k.replace(/([a-z0-9])([A-Z])/g, "$1 $2");
        const title = prefix === "spec"
          ? titleBase.charAt(0).toUpperCase() + titleBase.slice(1).toLowerCase()
          : `${prefix.charAt(0).toUpperCase() + prefix.slice(1)} / ${titleBase.charAt(0).toUpperCase() + titleBase.slice(1).toLowerCase()}`;
        sections.push({
          id: `${prefix}-${k}`,
          title,
          entries: [{ id: `${prefix}-${k}-0`, name: entryLabelForObject(v, 0), fields }],
        });
      }
    }
    if (scalarFields.length > 0) {
      sections.unshift({
        id: `${prefix}-scalars`,
        title: prefix.charAt(0).toUpperCase() + prefix.slice(1),
        entries: scalarFields.map((f, i) => ({
          id: `${prefix}-sc-${i}`,
          name: `${f.key}: ${f.value}`,
          fields: [],
        })),
      });
    }
  };

  if (isPlainObject(obj.spec)) addContainerSection("spec", obj.spec);
  if (isPlainObject(obj.status)) addContainerSection("status", obj.status);

  // Top-level custom sections (e.g. CiliumClusterwideNetworkPolicy `specs`).
  for (const [k, v] of Object.entries(obj)) {
    if (SKIP_OBJECT_TOP_KEYS.has(k) || k === "spec" || k === "status" || v === null || v === undefined) continue;
    if (Array.isArray(v) && v.length > 0) {
      const entries: HttpRouteEntry[] = [];
      v.forEach((item, idx) => {
        if (typeof item === "string" || typeof item === "number" || typeof item === "boolean") {
          entries.push({ id: `top-${k}-${idx}`, name: String(item), fields: [] });
        } else if (isPlainObject(item)) {
          entries.push({
            id: `top-${k}-${idx}`,
            name: entryLabelForObject(item, idx),
            fields: buildGenericRouteFields(item),
          });
        }
      });
      if (entries.length) {
        sections.push({ id: `top-${k}`, title: k.charAt(0).toUpperCase() + k.slice(1), entries });
      }
    } else if (isPlainObject(v)) {
      const fields = buildGenericRouteFields(v);
      if (fields.length) {
        sections.push({
          id: `top-${k}`,
          title: k.charAt(0).toUpperCase() + k.slice(1),
          entries: [{ id: `top-${k}-0`, name: entryLabelForObject(v, 0), fields }],
        });
      }
    }
  }
  return sections;
}

/** Build YAML-like indented sections for HTTPRoute `spec` and `status` without `-` markers. */
export function buildHttpRouteSections(obj: Record<string, any> | null): HttpRouteSection[] {
  if (!obj) return [];
  const spec = isPlainObject(obj.spec) ? obj.spec : {};
  const status = isPlainObject(obj.status) ? obj.status : {};
  const sections: HttpRouteSection[] = [];

  if (Array.isArray(spec.parentRefs) && spec.parentRefs.length > 0) {
    sections.push({
      id: "parentRefs",
      title: "Parent refs",
      entries: spec.parentRefs.filter(isPlainObject).map((p, i) => ({
        id: `pr-${i}`,
        name: String(p.name ?? `parent-${i + 1}`),
        fields: buildGenericRouteFields(p),
      })),
    });
  }

  if (Array.isArray(spec.hostnames) && spec.hostnames.length > 0) {
    sections.push({
      id: "hostnames",
      title: "Hostnames",
      entries: spec.hostnames.map((h, i) => ({
        id: `host-${i}`,
        name: String(h),
        fields: [],
      })),
    });
  }

  if (Array.isArray(spec.rules) && spec.rules.length > 0) {
    sections.push({
      id: "rules",
      title: "Rules",
      entries: spec.rules.filter(isPlainObject).map((rule, i) => {
        const firstBackend = Array.isArray(rule.backendRefs) ? rule.backendRefs[0] : null;
        const ruleName =
          typeof rule.name === "string" && rule.name
            ? rule.name
            : isPlainObject(firstBackend) && firstBackend.name
              ? String(firstBackend.name)
              : `Rule ${i + 1}`;
        return {
          id: `rule-${i}`,
          name: ruleName,
          fields: buildGenericRouteFields(rule),
        };
      }),
    });
  }

  if (Array.isArray(status.parents) && status.parents.length > 0) {
    sections.push({
      id: "statusParents",
      title: "Status / Parents",
      entries: status.parents.filter(isPlainObject).map((p, i) => {
        const pr = isPlainObject(p.parentRef) ? p.parentRef : {};
        const name = String(pr.name ?? p.controllerName ?? `parent-${i + 1}`);
        return {
          id: `sp-${i}`,
          name,
          fields: buildGenericRouteFields(p),
        };
      }),
    });
  }

  return sections;
}


/** Extract resolved Service backendRefs from an HTTPRoute manifest. */
export function extractHttpRouteResolvedServices(
  obj: Record<string, any> | null,
  fallbackNamespace: string,
): HttpRouteResolvedService[] {
  if (!obj || !isPlainObject(obj.spec) || !Array.isArray(obj.spec.rules)) return [];
  const seen = new Set<string>();
  const out: HttpRouteResolvedService[] = [];
  for (const rule of obj.spec.rules) {
    if (!isPlainObject(rule) || !Array.isArray(rule.backendRefs)) continue;
    for (const ref of rule.backendRefs) {
      if (!isPlainObject(ref) || !ref.name) continue;
      const group = String(ref.group ?? "");
      const kind = String(ref.kind ?? "Service");
      if ((group !== "" && group !== "core") || kind !== "Service") continue;
      const name = String(ref.name);
      const namespace = String(ref.namespace ?? fallbackNamespace ?? "");
      const port = ref.port !== undefined && ref.port !== null ? String(ref.port) : "—";
      const weight = ref.weight !== undefined && ref.weight !== null ? String(ref.weight) : "—";
      const key = `${namespace}/${name}:${port}`;
      if (seen.has(key)) continue;
      seen.add(key);
      out.push({ key, name, namespace, port, weight });
    }
  }
  return out;
}

/** Extract resolved backend Services from an Ingress manifest. */
export function extractIngressResolvedServices(
  obj: Record<string, any> | null,
  fallbackNamespace: string,
): HttpRouteResolvedService[] {
  if (!obj || !isPlainObject(obj.spec)) return [];
  const seen = new Set<string>();
  const out: HttpRouteResolvedService[] = [];
  const pushSvc = (svc: unknown) => {
    if (!isPlainObject(svc) || !svc.name) return;
    const name = String(svc.name);
    const namespace = String(fallbackNamespace ?? "");
    const pObj = isPlainObject(svc.port) ? svc.port : null;
    const port =
      pObj?.number !== undefined && pObj?.number !== null
        ? String(pObj.number)
        : typeof pObj?.name === "string" && pObj.name
          ? pObj.name
          : "—";
    const key = `${namespace}/${name}:${port}`;
    if (seen.has(key)) return;
    seen.add(key);
    out.push({ key, name, namespace, port, weight: "—" });
  };
  if (isPlainObject(obj.spec.defaultBackend)) {
    pushSvc(obj.spec.defaultBackend.service);
  }
  if (Array.isArray(obj.spec.rules)) {
    for (const rule of obj.spec.rules) {
      if (!isPlainObject(rule) || !isPlainObject(rule.http) || !Array.isArray(rule.http.paths)) continue;
      for (const path of rule.http.paths) {
        if (isPlainObject(path) && isPlainObject(path.backend)) {
          pushSvc(path.backend.service);
        }
      }
    }
  }
  return out;
}

export interface ControlledPodsPlan {
  mode: "owner" | "deployment" | "cronjob" | "service" | "node" | "namespace";
  uid: string;
  namespace: string;
  labelSelector: string;
  fieldSelector: string;
  emptyHint: string;
}

const directPodOwnerKinds = new Set([
  "apps/ReplicaSet",
  "apps/StatefulSet",
  "apps/DaemonSet",
  "batch/Job",
]);

/** Describe how to watch and filter controlled Pods for a selected object, or null if unsupported. */
export function buildControlledPodsPlan(
  kindKeyStr: string,
  obj: Record<string, any> | null,
  fallbackNamespace: string,
): ControlledPodsPlan | null {
  if (!obj) return null;
  const meta = (obj.metadata ?? {}) as Record<string, any>;
  const uid = String(meta.uid ?? "");
  const name = String(meta.name ?? "");
  const ns = String(meta.namespace ?? fallbackNamespace ?? "");

  if (kindKeyStr === "apps/Deployment") {
    return uid ? { mode: "deployment", uid, namespace: ns, labelSelector: "", fieldSelector: "", emptyHint: "" } : null;
  }
  if (kindKeyStr === "batch/CronJob") {
    return uid ? { mode: "cronjob", uid, namespace: ns, labelSelector: "", fieldSelector: "", emptyHint: "" } : null;
  }
  if (directPodOwnerKinds.has(kindKeyStr)) {
    return uid ? { mode: "owner", uid, namespace: ns, labelSelector: "", fieldSelector: "", emptyHint: "" } : null;
  }
  if (kindKeyStr === "/Service") {
    const entries = buildSelectorEntries(obj).sort(([a], [b]) => a.localeCompare(b));
    if (entries.length === 0) {
      return {
        mode: "service",
        uid,
        namespace: ns,
        labelSelector: "",
        fieldSelector: "",
        emptyHint: "No pod selector configured on this Service.",
      };
    }
    const labelSelector = entries.map(([k, v]) => `${k}=${v}`).join(",");
    return { mode: "service", uid, namespace: ns, labelSelector, fieldSelector: "", emptyHint: "" };
  }
  if (kindKeyStr === "/Node") {
    return {
      mode: "node",
      uid,
      namespace: "",
      labelSelector: "",
      fieldSelector: name ? `spec.nodeName=${name}` : "",
      emptyHint: "",
    };
  }
  if (kindKeyStr === "/Namespace") {
    return name
      ? { mode: "namespace", uid, namespace: name, labelSelector: "", fieldSelector: "", emptyHint: "" }
      : null;
  }
  return null;
}

/** Filter and deterministically sort Pod rows matching a ControlledPodsPlan. */
export function filterControlledPods(
  plan: ControlledPodsPlan | null,
  podRows: Iterable<Row>,
  childRows: Iterable<Row> = [],
): Row[] {
  if (!plan || plan.emptyHint) return [];
  let matches: Row[];
  if (plan.mode === "service" || plan.mode === "node" || plan.mode === "namespace") {
    matches = [...podRows];
  } else if (plan.mode === "owner") {
    matches = [];
    for (const r of podRows) {
      if (r.owner?.uid === plan.uid) matches.push(r);
    }
  } else {
    // Deployment -> ReplicaSets -> Pods; CronJob -> Jobs -> Pods.
    // Includes both old and new child controllers so rollout pods stay visible until old pods terminate.
    const childUids = new Set<string>();
    for (const c of childRows) {
      if (c.uid && c.owner?.uid === plan.uid) childUids.add(c.uid);
    }
    matches = [];
    if (childUids.size > 0) {
      for (const r of podRows) {
        if (r.owner?.uid && childUids.has(r.owner.uid)) matches.push(r);
      }
    }
  }
  matches.sort((a, b) => a.name.localeCompare(b.name) || a.namespace.localeCompare(b.namespace));
  return matches;
}

export interface PodSummaryColumns {
  readyIdx: number;
  statusIdx: number;
  restartsIdx: number;
}

/** Locate Ready, Status, and Restarts column indices from a Pod Table header. */
export function podSummaryColumns(cols: Column[]): PodSummaryColumns {
  let readyIdx = -1;
  let statusIdx = -1;
  let restartsIdx = -1;
  cols.forEach((c, i) => {
    const n = c.name.toLowerCase();
    if (n === "ready" && readyIdx === -1) readyIdx = i;
    else if ((n === "status" || n === "phase") && statusIdx === -1) statusIdx = i;
    else if (n === "restarts" && restartsIdx === -1) restartsIdx = i;
  });
  return { readyIdx, statusIdx, restartsIdx };
}

export interface WorkloadColumnIndices {
  readyIdx: number;
  desiredIdx: number;
  completionsIdx: number;
  statusIdx: number;
}

const completedStatuses = new Set(["completed", "complete", "succeeded"]);

function parseFraction(raw: string): [number, number] | null {
  const m = /^(\d+)\s*\/\s*(\d+)$/.exec(raw.trim());
  if (!m) return null;
  return [Number(m[1]), Number(m[2])];
}

/** Locate readiness-related column indices from a table's column definitions. */
export function workloadColumnIndices(cols: Column[]): WorkloadColumnIndices {
  let readyIdx = -1;
  let desiredIdx = -1;
  let completionsIdx = -1;
  let statusIdx = -1;
  cols.forEach((c, i) => {
    const n = c.name.toLowerCase();
    if (n === "ready" && readyIdx === -1) readyIdx = i;
    else if (n === "desired" && desiredIdx === -1) desiredIdx = i;
    else if (n === "completions" && completionsIdx === -1) completionsIdx = i;
    else if ((n === "status" || n === "phase") && statusIdx === -1) statusIdx = i;
  });
  return { readyIdx, desiredIdx, completionsIdx, statusIdx };
}

/**
 * Determine which columns (Name and/or Ready/Completions) should be highlighted
 * yellow for workloads that are not ready yet.
 * Scaled-to-zero (`0/0` or Desired `0`) and completed (`Complete`/`Completed`/`Succeeded`)
 * workloads remain normal; error states with unmet readiness are highlighted yellow.
 */
export function unreadyWorkloadCells(
  kindKeyStr: string,
  cells: string[],
  idx: WorkloadColumnIndices,
): { name: boolean; ready: boolean; completions: boolean } {
  const none = { name: false, ready: false, completions: false };
  const status = idx.statusIdx >= 0 ? (cells[idx.statusIdx] ?? "").trim().toLowerCase() : "";
  if (completedStatuses.has(status)) return none;

  if (kindKeyStr === "/Pod" || kindKeyStr === "apps/Deployment" || kindKeyStr === "apps/StatefulSet") {
    if (idx.readyIdx < 0) return none;
    const frac = parseFraction(cells[idx.readyIdx] ?? "");
    if (!frac) return none;
    const [ready, desired] = frac;
    if (desired === 0 || ready >= desired) return none;
    return { name: true, ready: true, completions: false };
  }

  if (kindKeyStr === "apps/ReplicaSet" || kindKeyStr === "apps/DaemonSet") {
    if (idx.desiredIdx < 0 || idx.readyIdx < 0) return none;
    const dStr = (cells[idx.desiredIdx] ?? "").trim();
    const rStr = (cells[idx.readyIdx] ?? "").trim();
    if (!/^\d+$/.test(dStr) || !/^\d+$/.test(rStr)) return none;
    const desired = Number(dStr);
    const ready = Number(rStr);
    if (desired === 0 || ready >= desired) return none;
    return { name: true, ready: false, completions: false };
  }

  if (kindKeyStr === "batch/Job") {
    if (idx.completionsIdx < 0) return none;
    const frac = parseFraction(cells[idx.completionsIdx] ?? "");
    if (!frac) return none;
    const [done, target] = frac;
    if (target === 0 || done >= target) return none;
    return { name: true, ready: false, completions: true };
  }

  return none;
}
