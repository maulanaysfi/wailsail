import test from "node:test";
import assert from "node:assert/strict";
import {
  SECRET_VALUE_MASK,
  age,
  buildConfigDataEntries,
  buildResourceMeter,
  clearMeasureTextCache,
  compareCells,
  decodeBase64Text,
  eventReasonTone,
  eventTypeTone,
  formatCPUMilli,
  formatLogTimestamp,
  formatMemoryBytes,
  maskSecretKey,
  measureTextWidth,
  parseCPUMilli,
  parseDrainGracePeriod,
  parseMemoryBytes,
  timezoneOptions,
  toastTimeoutMs,
  toneFor,
} from "../src/lib/format.ts";
import { abbreviateKind, groupResources, kindKey, resourceKey } from "../src/lib/resources.ts";
import {
  closePageTabState,
  findTabBySelection,
  formatPageTabTitle,
  navigatePageTab,
  openOrFocusTab,
  type PageTab,
} from "../src/lib/tabs.ts";
import {
  buildContainersList,
  buildControlledPodsPlan,
  buildGenericObjectSections,
  buildHttpRouteSections,
  buildIngressSections,
  buildSelectorEntries,
  buildSpecRows,
  extractHttpRouteResolvedServices,
  extractIngressResolvedServices,
  filterControlledPods,
  podSummaryColumns,
  unreadyWorkloadCells,
  workloadColumnIndices,
} from "../src/lib/specs.ts";
import { buildSelectorGroups } from "../src/lib/crdSpecs.ts";
import { tokenizeYaml, tokenizeYamlLine } from "../src/lib/yamlHighlight.ts";
import { computeLogWindow, entryOffset, type LogEntryItem } from "../src/lib/logWindow.ts";
import { pushNavEntry, type NavState } from "../src/lib/nav.ts";

test("maskSecretKey masks keys after first 4 chars and short keys as ****", () => {
  assert.equal(maskSecretKey(""), "****");
  assert.equal(maskSecretKey("pin"), "****");
  assert.equal(maskSecretKey("port"), "****");
  assert.equal(maskSecretKey("tls.crt"), "tls.***");
  assert.equal(maskSecretKey("password"), "pass****");
  assert.equal(SECRET_VALUE_MASK.length, 20);
});

test("decodeBase64Text decodes UTF-8 and falls back to base64 on binary", () => {
  assert.deepEqual(decodeBase64Text(""), { text: "", binary: false });
  assert.deepEqual(decodeBase64Text(btoa("hello\nworld")), { text: "hello\nworld", binary: false });
  assert.deepEqual(decodeBase64Text("AP//fw=="), { text: "AP//fw==", binary: true });
  assert.deepEqual(decodeBase64Text("!!!not-base64!!!"), { text: "!!!not-base64!!!", binary: true });
});

test("buildConfigDataEntries extracts ConfigMap and Secret pairs", () => {
  const sec = buildConfigDataEntries(
    { data: { "db.url": btoa("postgres://db"), pin: btoa("1234") }, stringData: { note: "hi" } },
    true,
  );
  assert.deepEqual(
    sec.map((e) => [e.source, e.key, e.maskedKey, e.value]),
    [
      ["data", "db.url", "db.u**", "postgres://db"],
      ["data", "pin", "****", "1234"],
      ["stringData", "note", "****", "hi"],
    ],
  );

  const cm = buildConfigDataEntries({ data: { a: "1" }, binaryData: { b: "AQID" } }, false);
  assert.equal(cm.length, 2);
  assert.equal(cm[1].source, "binaryData");
  assert.equal(cm[1].binary, true);
});

test("buildResourceMeter computes request marks and color thresholds", () => {
  const plain = buildResourceMeter("cpu", 100, null, null);
  assert.equal(plain.showBar, false);
  assert.equal(plain.usedText, "100m");

  const reqOnly = buildResourceMeter("cpu", 200, "200m", null);
  assert.equal(reqOnly.showBar, true);
  assert.equal(reqOnly.requestMarkPct, 25);
  assert.equal(reqOnly.requestMarkWarn, true);
  assert.equal(reqOnly.tone, "ok");

  const warn = buildResourceMeter("memory", 85 * 1024 * 1024, "50Mi", "100Mi");
  assert.equal(warn.requestMarkPct, 50);
  assert.equal(warn.requestMarkWarn, false);
  assert.equal(warn.tone, "warn");

  const bad = buildResourceMeter("cpu", 960, "500m", "1");
  assert.equal(bad.tone, "bad");

  const noMetrics = buildResourceMeter("cpu", null, "100m", "500m", false);
  assert.equal(noMetrics.showBar, false);
  assert.equal(noMetrics.plainText, "Req 100m / Lim 500m");

  const noMetricsReqOnly = buildResourceMeter("memory", null, "128Mi", null, false);
  assert.equal(noMetricsReqOnly.showBar, false);
  assert.equal(noMetricsReqOnly.plainText, "Req 128Mi");

  const noMetricsEmpty = buildResourceMeter("cpu", null, null, null, false);
  assert.equal(noMetricsEmpty.showBar, false);
  assert.equal(noMetricsEmpty.plainText, "N/A");
});

test("measureTextWidth caches and clears cleanly", () => {
  clearMeasureTextCache();
  assert.equal(measureTextWidth("", "12px sans-serif"), 0);
  const w1 = measureTextWidth("250m", "12px sans-serif");
  assert.equal(w1, 32);
  assert.equal(measureTextWidth("250m", "12px sans-serif"), w1);
  assert.equal(measureTextWidth("250m", "12px sans-serif", true), w1);
  clearMeasureTextCache();
  assert.equal(measureTextWidth("250m", "12px sans-serif"), w1);
});

test("specs helpers extract Service, Deployment, and Pod container summaries", () => {
  const svcRows = buildSpecRows("Service", {
    spec: {
      type: "ClusterIP",
      clusterIP: "10.0.0.1",
      ports: [{ name: "http", port: 80, targetPort: 8080, protocol: "TCP" }],
      selector: { app: "web" },
    },
  });
  const portsRow = svcRows.find((r) => r.label === "Ports");
  assert.ok(portsRow);
  assert.equal(portsRow.copy, undefined);
  assert.deepEqual(buildSelectorEntries({ spec: { selector: { app: "web" } } }), [["app", "web"]]);

  const containers = buildContainersList(
    "Pod",
    {
      spec: {
        containers: [
          { name: "app", image: "nginx:1.27", resources: { requests: { cpu: "100m" }, limits: { cpu: "500m" } } },
        ],
      },
      status: {
        containerStatuses: [{ name: "app", ready: true, restartCount: 2, state: { running: {} } }],
      },
    },
    { app: { cpuMilli: 250, memoryBytes: 64 * 1024 * 1024 } },
  );
  assert.equal(containers.length, 1);
  assert.equal(containers[0].state, "Running (Ready)");
  assert.equal(containers[0].cpu.usedPct, 50);

  const depRows = buildSpecRows("Deployment", {
    spec: {
      replicas: 2,
      paused: true,
      progressDeadlineSeconds: 600,
      strategy: { type: "RollingUpdate", rollingUpdate: { maxSurge: "25%", maxUnavailable: 0 } },
      template: {
        spec: {
          serviceAccountName: "web-sa",
          priorityClassName: "high-priority",
          runtimeClassName: "kata",
          schedulerName: "default-scheduler",
          dnsPolicy: "ClusterFirst",
          terminationGracePeriodSeconds: 45,
          hostNetwork: true,
          securityContext: { runAsNonRoot: true, fsGroup: 1000, seccompProfile: { type: "RuntimeDefault" } },
          imagePullSecrets: [{ name: "regcred" }],
          nodeSelector: { disktype: "ssd", zone: "us-east-1a" },
          tolerations: [
            { key: "dedicated", operator: "Equal", value: "web", effect: "NoSchedule" },
            { key: "node.kubernetes.io/not-ready", operator: "Exists", effect: "NoExecute", tolerationSeconds: 300 },
          ],
          affinity: {
            nodeAffinity: {
              requiredDuringSchedulingIgnoredDuringExecution: {
                nodeSelectorTerms: [{ matchExpressions: [{ key: "arch", operator: "In", values: ["amd64"] }] }],
              },
            },
            podAntiAffinity: {
              preferredDuringSchedulingIgnoredDuringExecution: [
                {
                  weight: 100,
                  podAffinityTerm: {
                    topologyKey: "kubernetes.io/hostname",
                    labelSelector: { matchLabels: { app: "web" } },
                  },
                },
              ],
            },
          },
          topologySpreadConstraints: [
            {
              maxSkew: 1,
              topologyKey: "topology.kubernetes.io/zone",
              whenUnsatisfiable: "DoNotSchedule",
              labelSelector: { matchLabels: { app: "web" } },
            },
          ],
          volumes: [{ name: "cfg", configMap: { name: "app-cfg" } }, { name: "tmp", emptyDir: {} }],
        },
      },
    },
    status: { readyReplicas: 2, updatedReplicas: 2, availableReplicas: 2 },
  });
  const byLabel = new Map(depRows.map((r) => [r.label, r]));
  assert.equal(byLabel.get("Strategy")?.value, "RollingUpdate");
  assert.equal(byLabel.get("Paused")?.value, "Yes");
  assert.equal(byLabel.get("Progress deadline")?.value, "600s");
  assert.equal(byLabel.get("Service account")?.value, "web-sa");
  assert.equal(byLabel.get("Node selector")?.value, "disktype=ssd\nzone=us-east-1a");
  assert.match(byLabel.get("Tolerations")?.value ?? "", /dedicated=web:NoSchedule/);
  assert.match(byLabel.get("Tolerations")?.value ?? "", /300s/);
  assert.match(byLabel.get("Affinity")?.value ?? "", /node required: arch In \(amd64\)/);
  assert.match(byLabel.get("Affinity")?.value ?? "", /anti-pod preferred\(100\)/);
  assert.match(byLabel.get("Topology spread")?.value ?? "", /maxSkew=1 topology\.kubernetes\.io\/zone/);
  assert.equal(byLabel.get("Security context")?.value, "runAsNonRoot=true, fsGroup=1000, seccomp=RuntimeDefault");
  assert.equal(byLabel.get("Volumes")?.value, "cfg (cm:app-cfg)\ntmp (emptyDir)");
  assert.equal(byLabel.get("Host access")?.tone, "warn");
});

test("tokenizeYaml preserves exact source text and highlights Kubernetes YAML tokens", () => {
  const sample = [
    "---",
    "apiVersion: apps/v1",
    "kind: Deployment # workload",
    "metadata:",
    '  "app.kubernetes.io/name": web',
    "  url: https://example.com:8443/path#frag",
    "spec:",
    "  replicas: 3",
    "  paused: false",
    "  nullField: null",
    "  template:",
    "    - image: nginx:1.27",
    "      command: |- ",
    "        echo 'hello' # inline comment",
  ].join("\n");

  const tokenized = tokenizeYaml(sample);
  assert.equal(
    tokenized.map((line) => line.map((t) => t.text).join("")).join("\n"),
    sample,
  );

  const kindLine = tokenizeYamlLine("kind: Deployment # workload");
  assert.deepEqual(
    kindLine.map((t) => [t.type, t.text]),
    [
      ["key", "kind"],
      ["punct", ":"],
      ["plain", " "],
      ["str", "Deployment"],
      ["plain", " "],
      ["comment", "# workload"],
    ],
  );

  const urlLine = tokenizeYamlLine("  url: https://example.com:8443/path#frag");
  assert.deepEqual(
    urlLine.map((t) => [t.type, t.text]),
    [
      ["plain", "  "],
      ["key", "url"],
      ["punct", ":"],
      ["plain", " "],
      ["str", "https://example.com:8443/path#frag"],
    ],
  );

  assert.equal(tokenizeYamlLine("  replicas: 3").find((t) => t.type === "num")?.text, "3");
  assert.equal(tokenizeYamlLine("  paused: false").find((t) => t.type === "bool")?.text, "false");
  assert.equal(tokenizeYamlLine("  nullField: null").find((t) => t.type === "null")?.text, "null");
});

test("controlled pods plan and filter support Deployment rollouts, Services, and Nodes", () => {
  const depPlan = buildControlledPodsPlan("apps/Deployment", { metadata: { uid: "dep-1", namespace: "prod" } }, "prod");
  assert.ok(depPlan);
  assert.equal(depPlan.mode, "deployment");

  const rsOld = { key: "rs-old", uid: "rs-old", name: "web-111", namespace: "prod", created: "", cells: [], owner: { uid: "dep-1", apiVersion: "apps/v1", kind: "ReplicaSet", name: "web" } };
  const rsNew = { key: "rs-new", uid: "rs-new", name: "web-222", namespace: "prod", created: "", cells: [], owner: { uid: "dep-1", apiVersion: "apps/v1", kind: "ReplicaSet", name: "web" } };
  const otherRs = { key: "rs-x", uid: "rs-x", name: "other", namespace: "prod", created: "", cells: [], owner: { uid: "dep-2", apiVersion: "apps/v1", kind: "ReplicaSet", name: "other" } };
  const p1 = { key: "p1", uid: "p1", name: "web-111-a", namespace: "prod", created: "", cells: [], owner: { uid: "rs-old", apiVersion: "apps/v1", kind: "ReplicaSet", name: "web-111" } };
  const p2 = { key: "p2", uid: "p2", name: "web-222-b", namespace: "prod", created: "", cells: [], owner: { uid: "rs-new", apiVersion: "apps/v1", kind: "ReplicaSet", name: "web-222" } };
  const pOther = { key: "p3", uid: "p3", name: "other-1", namespace: "prod", created: "", cells: [], owner: { uid: "rs-x", apiVersion: "apps/v1", kind: "ReplicaSet", name: "other" } };

  assert.deepEqual(
    filterControlledPods(depPlan, [p2, pOther, p1], [rsOld, rsNew, otherRs]).map((r) => r.name),
    ["web-111-a", "web-222-b"],
  );

  const svcEmpty = buildControlledPodsPlan("/Service", { metadata: { uid: "s1", namespace: "default" }, spec: {} }, "default");
  assert.ok(svcEmpty?.emptyHint);
  const svcSel = buildControlledPodsPlan("/Service", { metadata: { uid: "s2", namespace: "prod" }, spec: { selector: { tier: "api", app: "web" } } }, "prod");
  assert.equal(svcSel?.labelSelector, "app=web,tier=api");

  const nodePlan = buildControlledPodsPlan("/Node", { metadata: { uid: "n1", name: "worker-1" } }, "");
  assert.equal(nodePlan?.fieldSelector, "spec.nodeName=worker-1");
  assert.equal(nodePlan?.namespace, "");

  const nsPlan = buildControlledPodsPlan("/Namespace", { metadata: { uid: "ns1", name: "prod" } }, "");
  assert.equal(nsPlan?.mode, "namespace");
  assert.equal(nsPlan?.namespace, "prod");
  assert.deepEqual(filterControlledPods(nsPlan, [p1]).map((r) => r.name), ["web-111-a"]);

  assert.deepEqual(
    podSummaryColumns([
      { name: "Name", type: "string", description: "", priority: 0 },
      { name: "Ready", type: "string", description: "", priority: 0 },
      { name: "Status", type: "string", description: "", priority: 0 },
      { name: "Restarts", type: "integer", description: "", priority: 0 },
    ]),
    { readyIdx: 1, statusIdx: 2, restartsIdx: 3 },
  );
});

test("unreadyWorkloadCells highlights expected columns and respects 0/0, Completed, and errors", () => {
  const podCols = workloadColumnIndices([
    { name: "Name", type: "string", description: "", priority: 0 },
    { name: "Ready", type: "string", description: "", priority: 0 },
    { name: "Status", type: "string", description: "", priority: 0 },
  ]);
  assert.deepEqual(unreadyWorkloadCells("/Pod", ["p", "1/1", "Running"], podCols), { name: false, ready: false, completions: false });
  assert.deepEqual(unreadyWorkloadCells("/Pod", ["p", "0/1", "Pending"], podCols), { name: true, ready: true, completions: false });
  assert.deepEqual(unreadyWorkloadCells("/Pod", ["p", "0/1", "CrashLoopBackOff"], podCols), { name: true, ready: true, completions: false });
  assert.deepEqual(unreadyWorkloadCells("/Pod", ["p", "0/1", "Completed"], podCols), { name: false, ready: false, completions: false });

  const depCols = workloadColumnIndices([
    { name: "Name", type: "string", description: "", priority: 0 },
    { name: "Ready", type: "string", description: "", priority: 0 },
  ]);
  assert.deepEqual(unreadyWorkloadCells("apps/Deployment", ["d", "0/0"], depCols), { name: false, ready: false, completions: false });
  assert.deepEqual(unreadyWorkloadCells("apps/Deployment", ["d", "1/3"], depCols), { name: true, ready: true, completions: false });
  assert.deepEqual(unreadyWorkloadCells("apps/StatefulSet", ["s", "0/2"], depCols), { name: true, ready: true, completions: false });

  const rsCols = workloadColumnIndices([
    { name: "Name", type: "string", description: "", priority: 0 },
    { name: "Desired", type: "integer", description: "", priority: 0 },
    { name: "Current", type: "integer", description: "", priority: 0 },
    { name: "Ready", type: "integer", description: "", priority: 0 },
  ]);
  assert.deepEqual(unreadyWorkloadCells("apps/ReplicaSet", ["rs", "0", "0", "0"], rsCols), { name: false, ready: false, completions: false });
  assert.deepEqual(unreadyWorkloadCells("apps/ReplicaSet", ["rs", "3", "3", "2"], rsCols), { name: true, ready: false, completions: false });
  assert.deepEqual(unreadyWorkloadCells("apps/DaemonSet", ["ds", "4", "4", "3"], rsCols), { name: true, ready: false, completions: false });

  const jobCols = workloadColumnIndices([
    { name: "Name", type: "string", description: "", priority: 0 },
    { name: "Status", type: "string", description: "", priority: 0 },
    { name: "Completions", type: "string", description: "", priority: 0 },
  ]);
  assert.deepEqual(unreadyWorkloadCells("batch/Job", ["j", "Running", "0/1"], jobCols), { name: true, ready: false, completions: true });
  assert.deepEqual(unreadyWorkloadCells("batch/Job", ["j", "Failed", "0/1"], jobCols), { name: true, ready: false, completions: true });
  assert.deepEqual(unreadyWorkloadCells("batch/Job", ["j", "Complete", "1/1"], jobCols), { name: false, ready: false, completions: false });
});

test("groupResources places Helm section right after Cluster and toneFor maps Helm statuses", () => {
  const groups = groupResources([
    { group: "", version: "v1", resource: "nodes", kind: "Node", namespaced: false },
    { group: "helm.sh", version: "v1", resource: "releases", kind: "Release", namespaced: true },
    { group: "", version: "v1", resource: "pods", kind: "Pod", namespaced: true },
  ]);
  assert.deepEqual(
    groups.map((g) => g.name),
    ["Cluster", "Helm", "Workloads"],
  );
  assert.equal(groups[1].items[0].kind, "Release");
  assert.equal(toneFor("deployed"), "ok");
  assert.equal(toneFor("superseded"), "muted");
  assert.equal(toneFor("pending-upgrade"), "warn");
  assert.equal(toneFor("failed"), "bad");
});

test("computeLogWindow handles unwrapped and wrapped rows without blank overshoot", () => {
  const mk = (id: number, body: string, pod = "web-0"): LogEntryItem => ({
    id,
    lower: `${pod} ${body}`.toLowerCase(),
    pod,
    podColor: 0,
    ts: "",
    body,
  });

  // 400 wrapped lines (~48px each via measured cache, totalHeight = 19200px).
  const entries = Array.from({ length: 400 }, (_, i) => mk(i + 1, "x".repeat(180)));
  const measured = new Map<number, number>(entries.map((e) => [e.id, 48]));

  // Previously fixed 16px math with scrollTop=16000 computed first=1000 > total=400 -> 0 items.
  const wrapped = computeLogWindow(entries, {
    wrap: true,
    stickBottom: false,
    scrollTop: 16000,
    viewportHeight: 320,
    viewportWidth: 640,
    measured,
    overscan: 10,
  });
  assert.ok(wrapped.items.length > 0);
  assert.equal(wrapped.first, 323);
  assert.equal(wrapped.topPad, 323 * 48);
  assert.equal(wrapped.totalHeight, 400 * 48);
  assert.equal(wrapped.topPad + wrapped.items.length * 48 + wrapped.bottomPad, wrapped.totalHeight);

  // Toggling wrap calculates target offset for anchor preservation.
  assert.equal(entryOffset(entries, 11, false, measured, 640), 10 * 16);
  assert.equal(entryOffset(entries, 11, true, measured, 640), 10 * 48);

  // Search-filtered shrink clamps unwrapped scrollTop so items stay visible.
  const unwrappedClamped = computeLogWindow(entries.slice(0, 10), {
    wrap: false,
    stickBottom: false,
    scrollTop: 50000,
    viewportHeight: 320,
    viewportWidth: 640,
    measured,
    overscan: 5,
  });
  assert.equal(unwrappedClamped.items.length, 10);
  assert.equal(unwrappedClamped.topPad, 0);
  assert.equal(unwrappedClamped.bottomPad, 0);
});

test("buildSpecRows and buildSelectorGroups render CRD specs cleanly with 5-item cap and CRD summary", () => {
  const poolRows = buildSpecRows("CiliumLoadBalancerIPPool", {
    spec: {
      disabled: false,
      allowFirstLastIPs: "Yes",
      serviceSelector: { matchLabels: { env: "prod" }, matchExpressions: [{ key: "tier", operator: "In", values: ["web"] }] },
      blocks: [
        { cidr: "10.0.1.0/24" },
        { cidr: "10.0.2.0/24" },
        { cidr: "10.0.3.0/24" },
        { cidr: "10.0.4.0/24" },
        { cidr: "10.0.5.0/24" },
        { start: "10.0.6.10", stop: "10.0.6.20" },
      ],
    },
  });
  const disabledRow = poolRows.find((r) => r.label === "Disabled");
  assert.equal(disabledRow?.tone, "ok");
  assert.equal(poolRows.find((r) => r.label === "Allow first last IPs")?.value, "Yes");
  assert.equal(poolRows.some((r) => r.label.includes("Service selector")), false);
  const blocksRow = poolRows.find((r) => r.label === "CIDR Blocks");
  assert.ok(blocksRow);
  assert.equal(blocksRow.moreCount, 1);
  assert.ok(blocksRow.fullValue?.includes("start=10.0.6.10"));
  assert.ok(!blocksRow.value.includes("item(s)"));

  const l2Rows = buildSpecRows("CiliumL2AnnouncementPolicy", {
    spec: { externalIPs: true, loadBalancerIPs: true, interfaces: ["eth0"] },
  });
  assert.equal(l2Rows.find((r) => r.label === "External IPs")?.value, "true");
  assert.equal(l2Rows.find((r) => r.label === "Load balancer IPs")?.value, "true");

  const egwRows = buildSpecRows("CiliumEgressGatewayPolicy", {
    spec: { destinationCIDRs: ["0.0.0.0/0"], egressGateway: { egressIP: "10.0.0.10" } },
  });
  assert.equal(egwRows.find((r) => r.label === "Destination CIDRs")?.value, "0.0.0.0/0");

  const cnodeRows = buildSpecRows("CiliumNode", {
    spec: { bootid: "abc-123" },
  });
  assert.equal(cnodeRows.find((r) => r.label === "BootID")?.value, "abc-123");

  const ccnpDoc = {
    specs: [
      {
        description: "rule-one",
        nodeSelector: { matchLabels: { role: "worker" } },
        ingress: [{ fromEntities: ["host"], toPorts: [{ ports: [{ port: "9100", protocol: "TCP" }] }] }],
        egress: [{}],
      },
      {
        endpointSelector: { matchLabels: { app: "dns" } },
        egress: [{ toEntities: ["world"] }],
      },
    ],
  };
  const ccnpRows = buildSpecRows("CiliumClusterwideNetworkPolicy", ccnpDoc);
  const ccnpSelectors = buildSelectorGroups(ccnpDoc);
  assert.deepEqual(
    ccnpSelectors.map((s) => s.label),
    ["Rule 1 / Node selector", "Rule 2 / Endpoint selector"],
  );
  const r1Ingress = ccnpRows.find((r) => r.label === "Rule 1 / Ingress")?.value ?? "";
  assert.ok(r1Ingress.includes("port=9100"));
  assert.ok(!r1Ingress.includes("item(s)"));
  assert.equal(ccnpRows.find((r) => r.label === "Rule 1 / Egress")?.value, "* (allow all)");
  assert.ok(ccnpRows.find((r) => r.label === "Rule 2 / Egress")?.value.includes("toEntities=[world]"));

  const selectors = buildSelectorGroups({
    spec: {
      endpointSelector: {},
      serviceSelector: { matchLabels: { env: "prod" } },
      egressGateway: { nodeSelector: { matchLabels: { role: "gw" } } },
    },
  });
  assert.deepEqual(
    selectors.map((s) => s.label),
    ["Endpoint selector", "Service selector", "Egress gateway / Node selector"],
  );
  assert.equal(selectors[0].chips[0].value, "* (all)");
  assert.deepEqual(selectors[1].chips[0], { key: "env", value: "prod" });

  const envoyRows = buildSpecRows("CiliumEnvoyConfig", {
    spec: {
      nodeSelector: { matchLabels: { role: "edge" } },
      resources: [{ "@type": "type.googleapis.com/envoy.config.listener.v3.Listener", name: "http-listener", hugeBlob: {} }],
    },
  });
  assert.equal(envoyRows.find((r) => r.label === "Resources")?.value, "Listener: http-listener");

  const identRows = buildSpecRows("CiliumIdentity", {
    "security-labels": { "k8s:app": "web", "k8s:io.kubernetes.pod.namespace": "default" },
  });
  assert.equal(identRows[0]?.label, "Security labels");
  assert.ok(identRows[0]?.value.includes("k8s:app=web"));

  const crdRows = buildSpecRows("CustomResourceDefinition", {
    spec: {
      group: "cilium.io",
      scope: "Cluster",
      names: { kind: "CiliumNode", plural: "ciliumnodes", shortNames: ["cn"] },
      versions: [
        {
          name: "v2",
          served: true,
          storage: true,
          additionalPrinterColumns: [{ name: "CiliumInternalIP", type: "string" }],
          schema: { openAPIV3Schema: { properties: { spec: { type: "object" } } } },
        },
      ],
    },
    status: { storedVersions: ["v2"] },
  });
  assert.equal(crdRows.find((r) => r.label === "Group")?.value, "cilium.io");
  assert.equal(crdRows.find((r) => r.label === "Versions")?.value, "v2 (storage, served)");
  assert.equal(crdRows.find((r) => r.label === "Printer columns")?.value, "CiliumInternalIP (string)");
  assert.equal(crdRows.some((r) => r.label.toLowerCase().includes("schema")), false);
});

test("toastTimeoutMs scales timeouts conditionally above 10 words and caps at 18s", () => {
  assert.equal(toastTimeoutMs("Pod deleted", "ok"), 3500);
  assert.equal(toastTimeoutMs("Path already added", "info"), 3500);
  assert.equal(toastTimeoutMs("Large action pending", "warn"), 5500);
  assert.equal(toastTimeoutMs("Connection refused", "error"), 8000);

  const twentyWords = Array.from({ length: 20 }, (_, i) => `word${i}`).join(" ");
  assert.equal(toastTimeoutMs(twentyWords, "info"), 3500 + 10 * 250);
  assert.equal(toastTimeoutMs(twentyWords, "warn"), 5500 + 10 * 250);
  assert.equal(toastTimeoutMs(twentyWords, "error"), 8000 + 10 * 250);

  const huge = Array.from({ length: 80 }, () => "token").join(" ");
  assert.equal(toastTimeoutMs(huge, "error"), 18_000);
});

test("formatLogTimestamp converts RFC3339 timestamps to selected timezone as YYYY-MM-DD HH:mm:ss", () => {
  assert.equal(formatLogTimestamp("2026-11-26T04:30:12.123456Z ", "UTC"), "2026-11-26 04:30:12 ");
  assert.equal(formatLogTimestamp("2026-11-26T04:30:12.123456Z ", "Asia/Jakarta"), "2026-11-26 11:30:12 ");
  assert.equal(formatLogTimestamp("2026-11-26T17:05:09Z", "UTC"), "2026-11-26 17:05:09");
  assert.equal(formatLogTimestamp("2026-11-26T00:05:09Z ", "UTC"), "2026-11-26 00:05:09 ");
  assert.equal(formatLogTimestamp("2026-11-26T04:30:12Z ", "Invalid/Zone"), "2026-11-26T04:30:12Z ");

  const zones = timezoneOptions();
  assert.equal(zones[0].value, "local");
  assert.equal(zones[1].value, "UTC");
  assert.ok(zones.some((z) => z.value === "Asia/Jakarta"));
});

test("pushNavEntry tracks resource and object visits while deduplicating and truncating forward branch", () => {
  let nav: NavState = { entries: [], index: -1 };
  nav = pushNavEntry(nav, { resourceKey: "/pods", selection: null });
  nav = pushNavEntry(nav, { resourceKey: "/pods", selection: null }); // duplicate skipped
  assert.equal(nav.entries.length, 1);
  assert.equal(nav.index, 0);

  nav = pushNavEntry(nav, {
    resourceKey: "apps/deployments",
    selection: { resourceKey: "apps/deployments", namespace: "default", name: "web" },
  });
  nav = pushNavEntry(nav, {
    resourceKey: "/pods",
    selection: { resourceKey: "/pods", namespace: "default", name: "web-1" },
  });
  assert.equal(nav.index, 2);

  // Simulate stepping Back to index 1 then visiting a new resource.
  nav = pushNavEntry({ ...nav, index: 1 }, { resourceKey: "/services", selection: null });
  assert.equal(nav.entries.length, 3);
  assert.equal(nav.index, 2);
  assert.equal(nav.entries[2].resourceKey, "/services");
});

test("page tab helpers open/deduplicate, format prefix, find tabs, navigate history, and close to adjacent tab", () => {
  const podType = { group: "", version: "v1", resource: "pods", kind: "Pod", namespaced: true };
  const depType = { group: "apps", version: "v1", resource: "deployments", kind: "Deployment", namespaced: true };
  const pvcType = { group: "", version: "v1", resource: "persistentvolumeclaims", kind: "PersistentVolumeClaim", namespaced: true };
  let seq = 0;
  const makeId = () => `page-${++seq}`;

  assert.equal(formatPageTabTitle({ type: podType, namespace: "default", name: "web-0" }), "Pod/web-0");
  assert.equal(formatPageTabTitle({ type: pvcType, namespace: "default", name: "data-vol" }), "PVC/data-vol");

  let tabs: PageTab[] = [];
  let activeId: string | null = null;

  const first = openOrFocusTab(tabs, { type: depType, namespace: "default", name: "web" }, makeId);
  tabs = first.tabs;
  activeId = first.activeId;
  assert.equal(tabs.length, 1);
  assert.equal(activeId, "page-1");

  const dup = openOrFocusTab(tabs, { type: depType, namespace: "default", name: "web" }, makeId);
  assert.equal(dup.tabs.length, 1);
  assert.equal(dup.activeId, "page-1");
  assert.equal(findTabBySelection(tabs, { type: depType, namespace: "default", name: "web" })?.id, "page-1");
  assert.equal(findTabBySelection(tabs, { type: depType, namespace: "default", name: "other" }), undefined);

  const second = openOrFocusTab(tabs, { type: podType, namespace: "default", name: "web-0" }, makeId);
  tabs = second.tabs;
  activeId = second.activeId;
  assert.equal(tabs.length, 2);
  assert.equal(activeId, "page-2");

  tabs = navigatePageTab(tabs, "page-2", { type: depType, namespace: "default", name: "api" });
  assert.equal(tabs[1].selection.name, "api");
  assert.equal(tabs[1].nav.entries.length, 2);
  assert.equal(tabs[1].nav.index, 1);

  const closedSecond = closePageTabState(tabs, activeId, "page-2");
  tabs = closedSecond.tabs;
  activeId = closedSecond.activeId;
  assert.equal(tabs.length, 1);
  assert.equal(activeId, "page-1");

  const closedFirst = closePageTabState(tabs, activeId, "page-1");
  assert.equal(closedFirst.tabs.length, 0);
  assert.equal(closedFirst.activeId, null);
});

test("format and resource helpers handle age, cell sorting, quantities, and abbreviations", () => {
  const now = Date.parse("2026-11-26T12:00:00Z");
  assert.equal(age("2026-11-26T11:59:15Z", now), "45s");
  assert.equal(age("2026-11-26T11:48:00Z", now), "12m");
  assert.equal(age("2026-11-26T09:00:00Z", now), "3h");
  assert.equal(age("2026-11-21T12:00:00Z", now), "5d");
  assert.equal(age("", now), "");

  assert.ok(compareCells("2", "10") < 0);
  assert.ok(compareCells("alpha", "beta") < 0);

  assert.equal(parseCPUMilli("250m"), 250);
  assert.equal(parseCPUMilli("2"), 2000);
  assert.equal(parseCPUMilli("500000000n"), 500);
  assert.equal(formatCPUMilli(250), "250m");
  assert.equal(formatCPUMilli(1500), "1500m");
  assert.equal(formatCPUMilli(2000), "2000m");

  assert.equal(parseMemoryBytes("512Mi"), 512 * 1024 * 1024);
  assert.equal(parseMemoryBytes("1G"), 1_000_000_000);
  assert.equal(formatMemoryBytes(512 * 1024 * 1024), "512Mi");

  assert.equal(abbreviateKind("PersistentVolumeClaim"), "PVC");
  assert.equal(abbreviateKind("Pod"), "Pod");
  assert.equal(resourceKey({ group: "apps", resource: "deployments" }), "apps/deployments");
  assert.equal(kindKey({ group: "", kind: "Pod" }), "/Pod");
});

test("eventTypeTone and eventReasonTone color Warning, Normal, and critical reasons", () => {
  assert.equal(eventTypeTone("Warning"), "warn");
  assert.equal(eventTypeTone("Normal"), "muted");
  assert.equal(eventTypeTone(""), "");

  assert.equal(eventReasonTone("BackOff", "Warning"), "bad");
  assert.equal(eventReasonTone("FailedScheduling", "Warning"), "bad");
  assert.equal(eventReasonTone("Unhealthy", "Warning"), "bad");
  assert.equal(eventReasonTone("Evicted", "Warning"), "bad");
  assert.equal(eventReasonTone("ProvisioningFailed", "Warning"), "warn");
  assert.equal(eventReasonTone("Killing", "Normal"), "muted");
  assert.equal(eventReasonTone("Pulled", "Normal"), "muted");
  assert.equal(eventReasonTone("OOMKilled"), "bad");
});

test("buildHttpRouteSections and extractHttpRouteResolvedServices parse HTTPRoute specs and backends", () => {
  const route = {
    spec: {
      parentRefs: [{ group: "gateway.networking.k8s.io", kind: "Gateway", name: "edge-gw", namespace: "infra", sectionName: "https" }],
      hostnames: ["app.example.com"],
      rules: [
        {
          backendRefs: [
            { name: "web", port: 80, weight: 90 },
            { name: "web-canary", namespace: "canary", port: 8080, weight: 10 },
            { group: "custom.io", kind: "Bucket", name: "static" },
          ],
        },
      ],
    },
    status: {
      parents: [{ parentRef: { name: "edge-gw" }, controllerName: "cilium.io/gateway-controller" }],
    },
  };
  const sections = buildHttpRouteSections(route);
  assert.deepEqual(
    sections.map((s) => s.title),
    ["Parent refs", "Hostnames", "Rules", "Status / Parents"],
  );
  assert.equal(sections[0].entries[0].name, "edge-gw");
  assert.ok(sections[0].entries[0].fields.some((f) => f.key === "sectionName" && f.value === "https"));
  // Array list items use inline `-` marker (listItem: true) rather than `#1`.
  const rulesBackend = sections[2].entries[0].fields.find((f) => f.key === "backendRefs");
  assert.ok(rulesBackend?.children?.[0]?.listItem);
  assert.equal(rulesBackend?.children?.[0]?.key, "");

  const gwSections = buildGenericObjectSections({
    spec: {
      gatewayClassName: "cilium",
      listeners: [{ name: "https", port: 443, protocol: "HTTPS" }],
    },
    status: {
      addresses: [{ type: "IPAddress", value: "10.0.0.5" }],
    },
  });
  assert.deepEqual(
    gwSections.map((s) => s.title),
    ["Spec", "Listeners", "Status / Addresses"],
  );
  assert.equal(gwSections[1].entries[0].name, "https");

  const svcs = extractHttpRouteResolvedServices(route, "prod");
  assert.equal(svcs.length, 2);
  assert.deepEqual(svcs[0], { key: "prod/web:80", name: "web", namespace: "prod", port: "80", weight: "90" });
  assert.deepEqual(svcs[1], { key: "canary/web-canary:8080", name: "web-canary", namespace: "canary", port: "8080", weight: "10" });

  const ingSvcs = extractIngressResolvedServices(
    {
      spec: {
        defaultBackend: { service: { name: "fallback", port: { number: 80 } } },
        rules: [
          {
            host: "app.example.com",
            http: {
              paths: [
                { path: "/", backend: { service: { name: "web", port: { name: "http" } } } },
                { path: "/api", backend: { service: { name: "web", port: { name: "http" } } } },
              ],
            },
          },
        ],
      },
    },
    "prod",
  );
  assert.deepEqual(ingSvcs, [
    { key: "prod/fallback:80", name: "fallback", namespace: "prod", port: "80", weight: "—" },
    { key: "prod/web:http", name: "web", namespace: "prod", port: "http", weight: "—" },
  ]);
});

test("groupResources moves Gateway API and Cilium network policies into Network and hides missing CRDs", () => {
  const groups = groupResources([
    { group: "", version: "v1", resource: "services", kind: "Service", namespaced: true },
    { group: "gateway.networking.k8s.io", version: "v1", resource: "httproutes", kind: "HTTPRoute", namespaced: true },
    { group: "cilium.io", version: "v2", resource: "ciliumnetworkpolicies", kind: "CiliumNetworkPolicy", namespaced: true },
  ]);
  const net = groups.find((g) => g.name === "Network");
  assert.ok(net);
  assert.deepEqual(
    net.items.map((r) => r.kind),
    ["Service", "HTTPRoute"],
  );
  const cilium = groups.find((g) => g.name === "cilium.io");
  assert.ok(cilium && cilium.crd);
  assert.deepEqual(
    cilium.items.map((r) => r.kind),
    ["CiliumNetworkPolicy"],
  );
});

test("groupResources puts CSI* in Storage, CSR in Access, and remaining native kinds in System", () => {
  const groups = groupResources([
    { group: "storage.k8s.io", version: "v1", resource: "csidrivers", kind: "CSIDriver", namespaced: false },
    { group: "certificates.k8s.io", version: "v1", resource: "certificatesigningrequests", kind: "CertificateSigningRequest", namespaced: false },
    { group: "apps", version: "v1", resource: "controllerrevisions", kind: "ControllerRevision", namespaced: true },
    { group: "coordination.k8s.io", version: "v1", resource: "leases", kind: "Lease", namespaced: true },
    { group: "node.k8s.io", version: "v1", resource: "runtimeclasses", kind: "RuntimeClass", namespaced: false },
    { group: "apiregistration.k8s.io", version: "v1", resource: "apiservices", kind: "APIService", namespaced: false },
    { group: "admissionregistration.k8s.io", version: "v1", resource: "validatingwebhookconfigurations", kind: "ValidatingWebhookConfiguration", namespaced: false },
    { group: "admissionregistration.k8s.io", version: "v1", resource: "mutatingwebhookconfigurations", kind: "MutatingWebhookConfiguration", namespaced: false },
  ]);
  assert.deepEqual(
    groups.map((g) => g.name),
    ["Storage", "Access", "System"],
  );
  assert.deepEqual(groups[0].items.map((r) => r.kind), ["CSIDriver"]);
  assert.deepEqual(groups[1].items.map((r) => r.kind), ["CertificateSigningRequest"]);
  assert.deepEqual(groups[2].items.map((r) => r.kind), [
    "APIService",
    "ControllerRevision",
    "Lease",
    "MutatingWebhookConfiguration",
    "RuntimeClass",
    "ValidatingWebhookConfiguration",
  ]);
});

test("buildIngressSections and disconnected buildResourceMeter behave as expected", () => {
  const ing = {
    spec: {
      ingressClassName: "nginx",
      tls: [{ secretName: "app-tls", hosts: ["app.example.com"] }],
      rules: [{ host: "app.example.com", http: { paths: [{ path: "/", pathType: "Prefix" }] } }],
    },
    status: { loadBalancer: { ingress: [{ ip: "1.2.3.4" }] } },
  };
  const secs = buildIngressSections(ing);
  assert.deepEqual(
    secs.map((s) => s.title),
    ["Ingress class", "TLS", "Rules", "Status / Load balancer"],
  );

  const dis = buildResourceMeter("cpu", 250, "100m", "500m", true, true);
  assert.equal(dis.showBar, false);
  assert.equal(dis.plainText, "N/A");

  const noMetrics = buildResourceMeter("cpu", null, "100m", "500m", false, false);
  assert.equal(noMetrics.showBar, false);
  assert.equal(noMetrics.hasReqLimFallback, true);
  assert.equal(noMetrics.reqPart, "100m");
  assert.equal(noMetrics.limPart, "500m");
});

test("parseDrainGracePeriod handles number, null, and string values", () => {
  assert.equal(parseDrainGracePeriod(null), -1);
  assert.equal(parseDrainGracePeriod(undefined), -1);
  assert.equal(parseDrainGracePeriod(""), -1);
  assert.equal(parseDrainGracePeriod("   "), -1);
  assert.equal(parseDrainGracePeriod(0), 0);
  assert.equal(parseDrainGracePeriod(30), 30);
  assert.equal(parseDrainGracePeriod("45"), 45);
  assert.equal(parseDrainGracePeriod(-1), null);
  assert.equal(parseDrainGracePeriod(1.5), null);
  assert.equal(parseDrainGracePeriod("abc"), null);
  assert.equal(parseDrainGracePeriod(Number.NaN), null);
});
