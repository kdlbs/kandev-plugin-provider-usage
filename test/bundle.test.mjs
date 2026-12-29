import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

function bundleSource() {
  return readFileSync(new URL("../ui/bundle.js", import.meta.url), "utf8");
}

function statusMeterHelpers(now) {
  const sandbox = {
    window: { registerKandevPlugin() {} },
    Date: now == null ? Date : class extends Date { static now() { return now; } },
    Math,
    String,
    isFinite,
  };
  vm.runInNewContext(
    bundleSource() +
      "\nwindow.__statusMeterTest = {" +
      " statusBarMode: typeof statusBarMode === 'function' ? statusBarMode : null," +
      " statusBarParts: typeof statusBarParts === 'function' ? statusBarParts : null," +
      " usagePopoverPosition: typeof usagePopoverPosition === 'function' ? usagePopoverPosition : null," +
      " usagePanelWidth: typeof usagePanelWidth === 'function' ? usagePanelWidth : null," +
      " measureTabStripWidth: typeof measureTabStripWidth === 'function' ? measureTabStripWidth : null," +
      " orderProviders: typeof orderProviders === 'function' ? orderProviders : null," +
      " normalizeProviderOrder: typeof normalizeProviderOrder === 'function' ? normalizeProviderOrder : null," +
      " readTopBarProviderOrder: typeof readTopBarProviderOrder === 'function' ? readTopBarProviderOrder : null," +
      " saveTopBarProviderOrder: typeof saveTopBarProviderOrder === 'function' ? saveTopBarProviderOrder : null," +
      " reorderProviderPreference: typeof reorderProviderPreference === 'function' ? reorderProviderPreference : null," +
      " statusRefreshDelay: typeof statusRefreshDelay === 'function' ? statusRefreshDelay : null," +
      " statusMeterProviders: typeof statusMeterProviders === 'function' ? statusMeterProviders : null," +
      " statusMeterDetail: typeof statusMeterDetail === 'function' ? statusMeterDetail : null," +
      " statusMeterBar, statusMeterBarItem: typeof statusMeterBarItem === 'function' ? statusMeterBarItem : null," +
      " statusMeterDrawerRow: statusMeterDrawerRow," +
      " toolbarQuotaWarning: toolbarQuotaWarning," +
      " providerIcon: typeof providerIcon === 'function' ? providerIcon : null," +
      " providerPanel: providerPanel," +
      " sortUsageWindows: typeof sortUsageWindows === 'function' ? sortUsageWindows : null," +
      " windowDurationSeconds: typeof windowDurationSeconds === 'function' ? windowDurationSeconds : null," +
      " tabStrip: typeof tabStrip === 'function' ? tabStrip : null," +
      " readTopBarProviderPreference: typeof readTopBarProviderPreference === 'function' ? readTopBarProviderPreference : null," +
      " saveTopBarProviderPreference: typeof saveTopBarProviderPreference === 'function' ? saveTopBarProviderPreference : null," +
      " topBarSelectedProvider: typeof topBarSelectedProvider === 'function' ? topBarSelectedProvider : null," +
      " codexbarRow: typeof codexbarRow === 'function' ? codexbarRow : null," +
      " codexbarProblem: typeof codexbarProblem === 'function' ? codexbarProblem : null," +
      " translations: TRANSLATIONS" +
      " };",
    sandbox,
  );
  return sandbox.window.__statusMeterTest;
}

function registeredComponentSlots() {
  let plugin;
  const sandbox = {
    window: {
      registerKandevPlugin(_id, definition) {
        plugin = definition;
      },
    },
  };
  vm.runInNewContext(bundleSource(), sandbox);
  const slots = [];
  plugin.initialize(
    {
      registerComponent(slot) {
        slots.push(slot);
      },
    },
    {},
  );
  return slots;
}

function topbarStyleText() {
  let plugin;
  const styles = [];
  const document = {
    head: {
      appendChild(style) {
        styles.push(style);
      },
    },
    createElement() {
      return { id: "", textContent: "", parentNode: null };
    },
    getElementById() {
      return null;
    },
  };
  const sandbox = {
    Date,
    Math,
    String,
    isFinite,
    document,
    window: {
      registerKandevPlugin(_id, definition) {
        plugin = definition;
      },
    },
  };
  vm.runInNewContext(bundleSource(), sandbox);
  plugin.initialize({ registerComponent() {} }, {});
  return styles.map((style) => style.textContent).join("\n");
}

test("status-bar display defaults off and accepts every explicit presentation", () => {
  const { statusBarMode, statusBarParts } = statusMeterHelpers();

  assert.equal(typeof statusBarMode, "function");
  assert.equal(typeof statusBarParts, "function");
  assert.equal(statusBarMode(), "off");
  assert.equal(statusBarMode("off"), "off");
  assert.equal(statusBarMode("percentage"), "percentage");
  assert.equal(statusBarMode("meter"), "meter");
  assert.equal(statusBarMode("both"), "both");
  assert.equal(statusBarMode("unexpected"), "off");
  assert.equal(JSON.stringify(statusBarParts("off")), '{"meter":false,"percentage":false}');
  assert.equal(JSON.stringify(statusBarParts("percentage")), '{"meter":false,"percentage":true}');
  assert.equal(JSON.stringify(statusBarParts("meter")), '{"meter":true,"percentage":false}');
  assert.equal(JSON.stringify(statusBarParts("both")), '{"meter":true,"percentage":true}');
});

test("status meter keeps configured provider order and skips unavailable usage", () => {
  const { statusMeterProviders } = statusMeterHelpers();

  assert.equal(typeof statusMeterProviders, "function");
  const providers = statusMeterProviders({
    status_bar_providers: ["codex", "missing", "current", "claude"],
    providers: [
      { provider: "claude", windows: [] },
      { provider: "codex", windows: [] },
    ],
  }, "claude");

  assert.equal(providers.map((provider) => provider.provider).join(","), "codex,claude");
});

test("status meter exposes used, remaining, and reset for its main window", () => {
  const { statusMeterDetail } = statusMeterHelpers();

  assert.equal(typeof statusMeterDetail, "function");
  const detail = statusMeterDetail({
    windows: [
      { label: "5-hour", utilization_pct: 43, reset_description: "ResetsTomorrow" },
      { label: "Scoped", utilization_pct: 99, scoped: true },
    ],
  });

  assert.equal(detail.pct, 43);
  assert.equal(detail.used, "43% used");
  assert.equal(detail.remaining, "57% remaining");
  assert.equal(detail.reset, "Resets Tomorrow");
  assert.equal(detail.label, "5-hour");
});

test("registers provider usage in the global status bar right slot only", () => {
  const slots = registeredComponentSlots();

  assert.ok(slots.includes("app-status-bar-right"));
  assert.ok(!slots.includes("app-status-bar-left"));
});

test("only the legacy chat topbar button keeps plugin-owned dimensions", () => {
  const styles = topbarStyleText();

  assert.match(styles, /#provider-usage-topbar\[data-provider-usage-legacy=true\][^}]*height:28px/);
  assert.match(
    styles,
    /@media \(max-width:639px\)\{#provider-usage-topbar\[data-provider-usage-legacy=true\][^}]*height:44px/,
  );
  assert.match(styles, /\.provider-usage-menu \[data-provider-usage-panel\] button\{min-height:44px!important/);
  assert.match(styles, /button\.provider-usage-refresh\{min-height:20px;padding:1px 6px/);
  assert.match(styles, /button\.provider-usage-refresh,button\.provider-usage-refresh\{min-height:28px!important/);
  assert.doesNotMatch(styles, /\.provider-usage-menu button\{/);
  assert.doesNotMatch(styles, /#provider-usage-topbar\{height:/, "the host Action path has no copied dimensions");
});

function element(type, props, ...children) {
  return { type, props: props || {}, children };
}

function everyElement(node, predicate, out = []) {
  if (Array.isArray(node)) {
    node.forEach((child) => everyElement(child, predicate, out));
    return out;
  }
  if (!node || typeof node !== "object") return out;
  if (predicate(node)) out.push(node);
  everyElement(node.children, predicate, out);
  return out;
}

function renderedText(node) {
  if (Array.isArray(node)) return node.map(renderedText).join("");
  if (node == null || typeof node === "boolean") return "";
  if (typeof node !== "object") return String(node);
  return renderedText(node.children);
}

const cursorDetailNow = Date.parse("2026-09-10T12:00:00Z");

function cursorDetailFixture() {
  return {
    provider: "cursor", plan: "Cursor Ultra", fetched_at: "2026-09-10T12:00:00Z",
    windows: [
      { label: "Total Usage", utilization_pct: 27, reset_at: "2026-10-02T00:00:00Z" },
      { label: "Auto Usage", utilization_pct: 2, scoped: true, reset_at: "2026-10-02T00:00:00Z" },
      { label: "API Usage", utilization_pct: 100, scoped: true, reset_at: "2026-10-02T00:00:00Z" },
    ],
    extra_usage: { used: 364.04, currency: "USD" },
  };
}

test("Cursor panel fills Total, Auto and API bars with usage and shows extra spend", () => {
  const { providerPanel, statusMeterDetail } = statusMeterHelpers(cursorDetailNow);
  const usage = cursorDetailFixture();
  const panel = providerPanel({ jsx: element }, usage, 75, 90, usage.fetched_at, () => {}, false);
  const text = renderedText(panel);
  assert.match(text, /Total Usage.*27% used/);
  assert.match(text, /Auto Usage.*2\.0% used/);
  assert.match(text, /API Usage.*Limit reached.*100% used/);
  assert.match(text, /Extra Usage.*\$364\.04 spent/);
  const meters = everyElement(panel, (node) => node.props.role === "meter");
  assert.deepEqual(meters.map((node) => node.props["aria-valuenow"]), [27, 2, 100]);
  assert.deepEqual(meters.map((node) => node.props["aria-label"]), ["Total Usage used", "Auto Usage used", "API Usage used"]);
  assert.deepEqual(meters.map((node) => node.children[0].props.style.width), ["27%", "2%", "100%"]);
  assert.equal(statusMeterDetail(usage).pct, 27, "scoped API exhaustion must not replace the total in the compact pill");
  assert.equal(everyElement(panel, (node) => node.type === "details").length, 0);
});

test("Devin panel displays the returned quota windows and optional resets", () => {
  const { providerPanel } = statusMeterHelpers(cursorDetailNow);
  const withResets = providerPanel({ jsx: element }, {
    provider: "devin",
    windows: [
      { label: "daily", utilization_pct: 24, reset_at: "2026-09-11T00:00:00Z" },
      { label: "weekly", utilization_pct: 63, reset_at: "2026-09-14T00:00:00Z" },
    ],
  }, 75, 90, "", () => {}, false);
  assert.match(renderedText(withResets), /daily.*24% used.*resets in/);
  assert.match(renderedText(withResets), /weekly.*63% used.*resets in/);

  const withoutResets = providerPanel({ jsx: element }, {
    provider: "devin",
    windows: [{ label: "weekly", utilization_pct: 63 }],
  }, 75, 90, "", () => {}, false);
  assert.match(renderedText(withoutResets), /weekly.*63% used/);
  assert.doesNotMatch(renderedText(withoutResets), /resets/);
});

test("Cursor's single-window Enterprise response shows unknown metrics without inventing zeros", () => {
  const { providerPanel } = statusMeterHelpers(cursorDetailNow);
  const usage = { provider: "cursor", plan: "Cursor Enterprise", windows: [{ label: "Total Usage", utilization_pct: 2.6216666666666666 }] };
  const panel = providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false);
  const text = renderedText(panel);
  assert.match(text, /2\.6% used/);
  assert.match(text, /Auto UsageNot reported.*API UsageNot reported/);
  assert.match(text, /Extra UsageNot reported/);
  assert.doesNotMatch(text, /\$0|0% used/);
  assert.equal(everyElement(panel, (node) => node.props.role === "meter").length, 1);
});

test("Cursor details preserve zero personal spend, label team spend, and show quota warnings", () => {
  const { providerPanel } = statusMeterHelpers(cursorDetailNow);
  const usage = cursorDetailFixture();
  usage.extra_usage = { used: 0, limit: 250, currency: "USD" };
  usage.detail_warning = "Detailed quotas unavailable; showing the available quota.";
  let panel = providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false);
  assert.match(renderedText(panel), /\$0\.00 spentLimit \$250\.00/);
  assert.match(renderedText(panel), /Detailed quotas unavailable; showing the available quota/);
  assert.equal(everyElement(panel, (node) => node.type === "details").length, 0);
  usage.extra_usage = { used: 500, limit: 5000, currency: "USD", scope: "team" };
  panel = providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false);
  assert.match(renderedText(panel), /Extra Usage · team.*\$500\.00 spent.*shared across the team/);
});

test("Cursor detail data is present in the phone Status drawer too", () => {
  const { statusMeterDrawerRow } = statusMeterHelpers(cursorDetailNow);
  const row = statusMeterDrawerRow({ jsx: element }, cursorDetailFixture(), 75, 90);
  assert.match(renderedText(row), /Total Usage.*27% used.*Auto Usage.*2\.0% used.*API Usage.*100% used.*Extra Usage/);
  assert.equal(everyElement(row, (node) => node.type === "summary").length, 0);
});

test("Cursor selected team is visible in desktop and phone details", () => {
  const { providerPanel, statusMeterDrawerRow } = statusMeterHelpers(cursorDetailNow);
  const usage = { ...cursorDetailFixture(), team_id: "30677937", team_name: "Selected team" };
  const panel = providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false);
  const phone = statusMeterDrawerRow({ jsx: element }, usage, 75, 90);
  assert.match(renderedText(panel), /Selected team · Team 30677937/);
  assert.match(renderedText(phone), /Selected team · Team 30677937/);
});

test("Cursor team spend without a reported quota does not display a false zero percent", () => {
  const { providerPanel, statusMeterBarItem } = statusMeterHelpers(cursorDetailNow);
  const usage = { provider: "cursor", team_id: "30677937", windows: [], extra_usage: { used: 12.34, currency: "USD" } };
  const panel = providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false);
  assert.match(renderedText(panel), /Total UsageNot reported.*Extra Usage\$12\.34 spent/);
  const component = statusMeterBarItem({ jsx: element }, usage, 75, 90, "full", "both");
  assert.doesNotMatch(renderedText(component), /0%/);
  assert.match(renderedText(component), /—/);
});

test("Cursor overall team spend is not mislabeled as extra usage", () => {
  const { providerPanel } = statusMeterHelpers(cursorDetailNow);
  const usage = {
    provider: "cursor", team_id: "30677937",
    windows: [{ label: "Total Usage", utilization_pct: 28.6667, detail: "$8.60 of $30.00 personal limit" }],
    extra_usage: { used: 8.60, limit: 30, currency: "USD", label: "Total spend" },
    pace_primary: { stage: "behind", summary: "3% in reserve | Expected 32% used" },
  };
  const panel = providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false);
  const text = renderedText(panel);
  assert.match(text, /Total Usage.*29% used.*\$8\.60 of \$30\.00 personal limit/);
  assert.match(text, /3% in reserve/);
  assert.match(text, /Total spend\$8\.60 spentLimit \$30\.00/);
  assert.doesNotMatch(text, /Extra Usage/);
  assert.equal(everyElement(panel, (node) => node.props.role === "meter").length, 1);
});

test("Copilot shows the premium-interaction reserve pace", () => {
  const { providerPanel } = statusMeterHelpers(cursorDetailNow);
  const panel = providerPanel({ jsx: element }, {
    provider: "copilot", plan: "Business",
    windows: [{
      label: "Premium interactions", utilization_pct: 12.4,
      reset_at: "2026-10-01T00:00:00Z",
    }],
    pace_primary: {
      stage: "behind",
      summary: "39% in reserve | Expected 51% used",
    },
  }, 75, 90, "", () => {}, false);
  assert.match(renderedText(panel), /Premium interactions.*12% used.*39% in reserve/);
});

test("Copilot shows exact AI credit counters in the overlay and phone drawer", () => {
  const { providerPanel, statusMeterDrawerRow, statusMeterDetail } = statusMeterHelpers(cursorDetailNow);
  const usage = { provider: "copilot", windows: [], copilot_credits: {
    used: 3313, allowance: 25000, allowance_source: "settings", reset_at: "2026-10-01T00:00:00Z",
  } };
  for (const tree of [providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false),
    statusMeterDrawerRow({ jsx: element }, usage, 75, 90)]) {
    assert.match(renderedText(tree), /3,313 \/ 25,000 AI credits/);
    assert.match(renderedText(tree), /Configured monthly allowance/);
    const meters = everyElement(tree, node => node.props.role === "meter");
    assert.equal(meters.length, 1, "show the credit allowance once");
    assert.equal(meters[0].props["aria-valuenow"], 3313);
    assert.equal(meters[0].props["aria-valuemax"], 25000);
  }
  assert.equal(statusMeterDetail(usage).pct, 3313 / 25000 * 100);
  usage.windows = [{ label: "Premium interactions", utilization_pct: 14 }];
  assert.equal(statusMeterDetail(usage).pct, 14, "existing quota metrics retain priority");
});

test("Copilot credits preserve unknown totals, observed zero, and overage", () => {
  const { providerPanel, statusMeterDetail, statusMeterDrawerRow } = statusMeterHelpers(cursorDetailNow);
  for (const used of [0, 3313]) {
    const usage = { provider: "copilot", windows: [], copilot_credits: { used } };
    const panel = providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false);
    assert.match(renderedText(panel), used ? /3,313 AI credits/ : /(?<![\d,])0 AI credits/);
    assert.match(renderedText(panel), /Monthly allowance not reported/);
    assert.equal(everyElement(panel, node => node.props.role === "meter").length, 0);
    assert.equal(statusMeterDetail(usage).window, null, "unknown allowance must not become a zero-percent quota");
    const drawerText = renderedText(statusMeterDrawerRow({ jsx: element }, usage, 75, 90));
    assert.match(drawerText, used ? /3,313 AI credits/ : /(?<![\d,])0 AI credits/);
    assert.doesNotMatch(drawerText, /Usage unavailable/);
  }
  const overage = { provider: "copilot", copilot_credits: { used: 26000, allowance: 25000 } };
  const panel = providerPanel({ jsx: element }, overage, 75, 90, "", () => {}, false);
  assert.match(renderedText(panel), /26,000 \/ 25,000 AI credits/);
  assert.doesNotMatch(renderedText(panel), /Limit reached|quota exhausted/i);
  const missing = providerPanel({ jsx: element }, { provider: "copilot", windows: [] }, 75, 90, "", () => {}, false);
  assert.doesNotMatch(renderedText(missing), /AI credits|25,000/);
});

const resetCreditNow = Date.parse("2026-09-09T12:00:00Z");

test("every provider shows shorter quota windows first and keeps pace with its window", () => {
  const { providerPanel, statusMeterDetail, sortUsageWindows, windowDurationSeconds } = statusMeterHelpers();
  const host = { jsx: element, ui: { Button: "button" } };

  assert.equal(windowDurationSeconds({ window_seconds: 300 }), 300);
  assert.equal(windowDurationSeconds({ label: "5-hour" }), 18000);
  assert.equal(windowDurationSeconds({ label: "Weekly" }), 604800);
  assert.equal(windowDurationSeconds({ label: "2-week" }), 1209600);
  assert.equal(windowDurationSeconds({ label: "30-day" }), 2592000);
  assert.equal(windowDurationSeconds({ label: "Fable only" }), Infinity);
  assert.equal(
    sortUsageWindows([
      { label: "monthly" }, { label: "Fable only" }, { label: "5-hour", window_seconds: 18000 }, { label: "weekly" },
    ]).map((window) => window.label).join(","),
    "5-hour,weekly,monthly,Fable only",
    "known durations sort first and unknown labels keep their source order",
  );

  const claude = providerPanel(host, {
    provider: "claude",
    windows: [
      { label: "weekly", utilization_pct: 20 },
      { label: "5-hour", utilization_pct: 10 },
    ],
    pace_primary: { summary: "weekly pace" },
    pace_secondary: { summary: "5-hour pace" },
  }, 75, 90, "", () => {}, false);
  assert.match(renderedText(claude), /5-hour10% used5-hour pace.*weekly20% usedweekly pace/);

  const antigravity = {
    provider: "antigravity",
    windows: [],
    antigravity_quota_groups: [{ label: "Gemini", limits: [
      { label: "Weekly", utilization_pct: 5.3 },
      { label: "5-hour", utilization_pct: 0 },
    ] }],
  };
  assert.match(renderedText(providerPanel(host, antigravity, 75, 90, "", () => {}, false)), /5-hour0% used.*Weekly5\.3% used/);
  const tied = { provider: "antigravity", windows: [], antigravity_quota_groups: [{ label: "Gemini", limits: [
    { label: "Weekly", utilization_pct: 50 },
    { label: "5-hour", utilization_pct: 50 },
  ] }] };
  assert.equal(statusMeterDetail(tied).label, "Gemini 5-hour", "an equal peak keeps the shorter limit as the headline");

  const omp = providerPanel(host, {
    provider: "omp",
    accounts: ["Claude"],
    fetched_at: new Date().toISOString(),
    windows: [
      { account: 1, label: "Claude weekly", account_label: "weekly", window_seconds: 604800, utilization_pct: 20 },
      { account: 1, label: "Claude 5-hour", account_label: "5-hour", window_seconds: 18000, utilization_pct: 10 },
    ],
  }, 75, 90, "", () => {}, false);
  assert.match(renderedText(omp), /5-hour10% used.*weekly20% used/);
});

test("Codex shows reserve and deficit beside the correct quotas", () => {
  const { providerPanel, statusMeterDrawerRow } = statusMeterHelpers(resetCreditNow);
  const usage = {
    provider: "codex", plan: "pro",
    windows: [
      { label: "5-hour", utilization_pct: 10, pace: { stage: "behind", summary: "30% in reserve | Expected 40% used" } },
      { label: "weekly", utilization_pct: 13, pace: { stage: "ahead", summary: "5% in deficit | Expected 8% used" } },
      { label: "Scoped quota", utilization_pct: 20, scoped: true, pace: { stage: "behind", summary: "10% in reserve | Expected 30% used" } },
    ],
  };
  const panel = providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, true);
  assert.match(renderedText(panel), /5-hour10% used30% in reserveweekly13% used5% in deficit/);
  assert.match(renderedText(panel), /Scoped quota20% used10% in reserve/);
  assert.doesNotMatch(renderedText(panel), /Expected/);
  const drawer = statusMeterDrawerRow({ jsx: element }, usage, 75, 90);
  assert.match(renderedText(drawer), /13% used.*5% in deficit/);
  assert.doesNotMatch(renderedText(drawer), /30% in reserve/);
});

test("Codex weekly-only panels use their window pace and leave unknown pace hidden", () => {
  const { providerPanel, statusMeterDrawerRow } = statusMeterHelpers(resetCreditNow);
  const usage = {
    provider: "codex",
    pace_primary: { summary: "Wrong primary pace" },
    pace_secondary: { summary: "Wrong indexed pace" },
    windows: [
      { label: "weekly", utilization_pct: 13, pace: { stage: "onPace", summary: "On pace | Expected 13% used" } },
      { label: "Scoped quota", utilization_pct: 50, scoped: true },
    ],
  };
  const panel = providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false);
  assert.match(renderedText(panel), /weekly13% usedOn paceScoped quota50% used/);
  assert.doesNotMatch(renderedText(panel), /Wrong/);
  assert.match(renderedText(statusMeterDrawerRow({ jsx: element }, usage, 75, 90)), /On pace/);
  delete usage.windows[0].pace;
  for (const component of [
    providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false),
    statusMeterDrawerRow({ jsx: element }, usage, 75, 90),
  ]) {
    assert.doesNotMatch(renderedText(component), /Wrong|On pace|in reserve|in deficit/);
  }
});

function codexPanel(resetCredits, now = resetCreditNow) {
  const { providerPanel } = statusMeterHelpers(now);
  return providerPanel({ jsx: element }, {
    provider: "codex",
    windows: [{ label: "5-hour", utilization_pct: 42, reset_at: "2026-09-09T15:00:00Z" }],
    reset_credits: resetCredits,
  }, 75, 90, "2026-09-09T12:00:00Z", () => {}, true);
}

test("Codex panel shows the reported credit balance above manual resets", () => {
  const { providerPanel } = statusMeterHelpers(resetCreditNow);
  const usage = {
    provider: "codex",
    windows: [{ label: "weekly", utilization_pct: 100 }],
    reset_credits: { available_count: 1 },
  };
  const render = (data) => renderedText(providerPanel({ jsx: element }, data, 75, 90, "", () => {}, null));
  const amount = 12345.25;
  assert.ok(render({ ...usage, codex_credits_remaining: amount }).includes(
    "100% usedCredits remaining" + amount.toLocaleString() + "Manual resets1 available",
  ));
  assert.match(render({ ...usage, codex_credits_remaining: 0 }), /Credits remaining0Manual resets/);
  assert.doesNotMatch(render(usage), /Credits remaining/);
  assert.doesNotMatch(render({ ...usage, provider: "claude", codex_credits_remaining: amount }), /Credits remaining/);
});

const balances = {
  positive: { amount: "$6.14", status: "available", rows: [{ label: "Paid", value: "$5.00" }, { label: "Granted", value: "$1.14" }] },
  cny: { amount: "¥42.25", status: "available" },
  empty: { amount: "$0.00", status: "empty", note: "Add credits at platform.deepseek.com" },
  unusable: { status: "unusable", note: "Balance unavailable for API calls" },
};
const balanceUsage = name => ({ provider: "deepseek", windows: [], balance: balances[name] });

test("a balance shows its amount and breakdown in every panel without a meter or percentage", () => {
  const { providerPanel, statusMeterBar, statusMeterBarItem, statusMeterDrawerRow } = statusMeterHelpers();
  const host = { jsx: element };
  const views = name => {
    const usage = balanceUsage(name);
    return {
      panel: providerPanel(host, usage, 75, 90, "", () => {}, null),
      drawer: statusMeterDrawerRow(host, usage, 75, 90),
      ...Object.fromEntries(["percentage", "meter", "both"].map(mode => [mode, statusMeterBarItem(host, usage, 75, 90, "full", mode)])),
    };
  };
  const expected = { positive: /\$6\.14/, cny: /¥42\.25/, empty: /\$0\.00/, unusable: /Unusable/ };
  for (const [name, amount] of Object.entries(expected)) {
    for (const [view, tree] of Object.entries(views(name))) {
      assert.match(renderedText(tree), amount, `${name} ${view}`);
      assert.doesNotMatch(renderedText(tree), /%|No rate-limit/, `${name} ${view}`);
      assert.doesNotMatch(JSON.stringify(tree), /"role":"meter"|"height":"3px"|"width":"0%"/, `${name} ${view}`);
    }
  }
  for (const mode of ["percentage", "meter", "both"]) {
    const quota = { provider: "codex", windows: [{ label: "weekly", utilization_pct: 100 }] };
    const bar = (...providers) => statusMeterBar(host, { providers, status_bar_providers: ["all"] }, { density: "compact" }, mode, "");
    const layout = node => ["flexWrap", "rowGap", "flex", "minWidth", "gridTemplateColumns"].map(key => node.props.style[key]);
    const items = tree => everyElement(tree, node => node.props.role === "group").map(layout);
    const mixed = bar(quota, balanceUsage("positive"));
    assert.match(mixed.props.className, /overflow-hidden/);
    assert.deepEqual(layout(mixed).slice(0, 2), ["wrap", "24px"]);
    // The host's item does not shrink by itself, so wrapping depends on this rule.
    assert.equal(mixed.props["data-provider-usage-balances"], true);
    assert.match(renderedText(mixed), /^\[data-status-item-id\]:has\(\[data-provider-usage-balances\]\)\{flex-shrink:1\}/);
    // Only the icon and the reading count towards the quota's minimum width.
    const columns = { percentage: "max-content max-content", meter: "max-content minmax(40px,1fr)", both: "max-content minmax(0,1fr) max-content" }[mode];
    assert.deepEqual(items(mixed), [[undefined, undefined, undefined, "min-content", columns], [undefined, undefined, "0 0 auto", 0, undefined]]);
    // Letter icons may grow beside a balance, but not in a capped quota-only item.
    const letters = { ...quota, provider: "devin" };
    const iconWidth = tree => everyElement(tree, node => node.props["aria-label"] === "Devin" && node.props.role === "img")[0].props.style.width;
    assert.equal(iconWidth(bar(letters)), "13px");
    assert.equal(iconWidth(bar(letters, balanceUsage("positive"))), undefined);
    const quotaOnly = bar(quota);
    assert.deepEqual(layout(quotaOnly).slice(0, 2), [undefined, undefined]);
    assert.equal(everyElement(quotaOnly, node => node.type === "style").length, 0);
    assert.deepEqual(items(quotaOnly), [[undefined, undefined, undefined, 0, undefined]]);
  }
  assert.equal(everyElement(views("positive").drawer, node => /truncate/.test(node.props.className || "") && /Paid/.test(renderedText(node))).length, 0);
  for (const view of ["panel", "drawer"]) {
    assert.match(renderedText(views("positive")[view]), /Paid ?\$5\.00.*Granted ?\$1\.14/);
    assert.match(renderedText(views("empty")[view]), /No balance left.*Add credits at platform\.deepseek\.com/);
    assert.match(renderedText(views("unusable")[view]), /Balance unavailable for API calls/);
  }
});

test("Codex panel shows available manual resets and sorted expirations", () => {
  const panel = codexPanel({
    available_count: 5,
    credits: [
      { status: "available", expires_at: "2026-09-12T12:00:00Z" },
      { status: "redeemed", expires_at: "2026-09-11T12:00:00Z" },
      { status: "available", expires_at: "2026-09-08T12:00:00Z" },
      { status: "available" },
      { status: "available", expires_at: "2026-09-10T12:00:00Z" },
      { status: "unknown", expires_at: "2026-09-15T12:00:00Z" },
    ],
  });
  const text = renderedText(panel);
  assert.match(text, /Manual resets/);
  assert.match(text, /3 available/);
  const list = everyElement(panel, (node) => node.type === "ul")[0];
  const expiries = everyElement(list, (node) => node.type === "time");
  assert.deepEqual(expiries.map((node) => node.props.dateTime), [
    "2026-09-10T12:00:00Z", "2026-09-12T12:00:00Z",
  ]);
  assert.match(renderedText(list), /1 day.*3 days.*Expiry not reported/);
  assert.match(text, /42% usedresets in 3h 0m/, "quota countdown stays separate");
});

test("Codex panel distinguishes absent reset data from zero and count-only reports", () => {
  assert.doesNotMatch(renderedText(codexPanel()), /Manual resets/);
  assert.match(renderedText(codexPanel({ available_count: 0 })), /Manual resets0 available/);
  const text = renderedText(codexPanel({ available_count: 2 }));
  assert.match(text, /Manual resets2 available/);
  assert.doesNotMatch(text, /Expires|Expiry/, "no invented expirations for a summary-only report");
  for (const available_count of [0, 2]) {
    assert.equal(everyElement(codexPanel({ available_count }), (node) => node.type === "details").length, 0,
      "no empty disclosure when only a count is known");
  }
});

test("Codex panel stops counting a credit at its expiry between polls", () => {
  const resetCredits = {
    available_count: 1,
    credits: [{ status: "available", expires_at: "2026-09-09T13:00:00Z" }],
  };
  assert.match(renderedText(codexPanel(resetCredits)), /1 available.*Next expires.*1 hour/);
  const text = renderedText(codexPanel(resetCredits, Date.parse("2026-09-09T13:00:00Z")));
  assert.match(text, /Manual resets0 available/);
  assert.doesNotMatch(text, /Expires/);
});

test("Codex panel renders Windows reset summary with next expiry", () => {
  const text = renderedText(codexPanel({
    summary: "2 reset credits available",
    next_expires_at: "2026-09-10T12:00:00Z",
  }));
  assert.match(text, /Manual resets2 reset credits availableNext expires.*1 day/);
  assert.doesNotMatch(text, /0% used/);
});

test("phone Status drawer includes Codex manual reset details", () => {
  const { statusMeterDrawerRow } = statusMeterHelpers(resetCreditNow);
  const row = statusMeterDrawerRow({ jsx: element }, {
    provider: "codex",
    windows: [{ label: "weekly", utilization_pct: 42 }],
    reset_credits: {
      available_count: 1,
      credits: [{ status: "available", expires_at: "2026-09-10T12:00:00Z" }],
    },
  }, 75, 90);
  assert.match(renderedText(row), /Manual resets1 availableNext expires.*1 day/);
  assert.match(row.props.className, /items-start/, "provider icon stays aligned with the provider name");
});

test("manual resets keep count and nearest expiry in a collapsed native disclosure", () => {
  const panel = codexPanel({
    available_count: 2,
    credits: [
      { status: "available", expires_at: "2026-10-05T12:00:00Z" },
      { status: "available", expires_at: "2026-09-21T12:00:00Z" },
    ],
  });
  const disclosure = everyElement(panel, (node) => node.type === "details")[0];
  assert.ok(disclosure, "native disclosure provides keyboard/touch semantics");
  assert.ok(!disclosure.props.open, "inventory starts collapsed");
  const summary = everyElement(disclosure, (node) => node.type === "summary")[0];
  assert.ok(summary, "summary remains visible when the inventory is collapsed");
  assert.match(renderedText(summary), /Manual resets2 availableNext expires.*12 days/);
  assert.doesNotMatch(renderedText(summary), /26 days/);
  assert.equal(summary.props.style.minHeight, "44px", "entire summary is a phone-sized tap target");
  const list = everyElement(disclosure, (node) => node.type === "ul")[0];
  assert.equal(everyElement(list, (node) => node.type === "li").length, 2);
  assert.match(renderedText(list), /12 days.*26 days/);
});

test("manual reset details expose localized dates and exact timestamps without granular day countdowns", () => {
  const at = "2026-10-05T04:20:13Z";
  const panel = codexPanel({ credits: [{ status: "available", expires_at: at }] });
  const list = everyElement(panel, (node) => node.type === "ul")[0];
  const time = everyElement(list, (node) => node.type === "time")[0];
  const date = new Date(at);
  const short = date.toLocaleDateString(undefined, { month: "short", day: "numeric" });
  const exact = date.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "long" });
  assert.equal(time.props.dateTime, at);
  assert.ok(renderedText(list).includes(short), "calendar date is visible");
  assert.ok(renderedText(list).includes(exact), "exact local timestamp is visible on touch too");
  assert.match(renderedText(list), /25 days/);
  assert.doesNotMatch(renderedText(list), /25d|16h|Expires in/);
});

test("manual reset summary uses hours or minutes for imminent expiry", () => {
  for (const [at, expected] of [
    ["2026-09-09T14:30:00Z", /2 hours/],
    ["2026-09-09T12:15:00Z", /15 minutes/],
    ["2026-09-09T12:01:00Z", /1 minute/],
    ["2026-09-09T12:00:30Z", /under 1 minute/],
  ]) {
    const panel = codexPanel({ credits: [{ status: "available", expires_at: at }] });
    const summary = everyElement(panel, (node) => node.type === "summary")[0];
    assert.ok(summary);
    assert.match(renderedText(summary), expected);
  }
});

test("manual reset disclosure stays honest when every expiry is unknown", () => {
  const panel = codexPanel({ credits: [{ status: "available" }, { status: "available", expires_at: "invalid" }] });
  const summary = everyElement(panel, (node) => node.type === "summary")[0];
  assert.ok(summary);
  assert.match(renderedText(summary), /2 availableExpiry not reported/);
  assert.doesNotMatch(renderedText(summary), /Next expires/);
  assert.equal(everyElement(panel, (node) => node.type === "li").length, 2);
  assert.equal(everyElement(panel, (node) => node.type === "time").length, 0);
});

test("manual reset disclosure has scoped focus and reduced-motion styles", () => {
  const styles = topbarStyleText();
  assert.match(styles, /\.provider-reset-credits summary:focus-visible[^}]*outline:/);
  assert.match(styles, /\.provider-reset-credits summary::-webkit-details-marker[^}]*display:none/);
  assert.match(styles, /\.provider-reset-credits details\[open\][^}]*transform:rotate\(180deg\)/);
  assert.match(styles, /@media \(prefers-reduced-motion:reduce\)[\s\S]*transition:none/);
});

test("status-bar item renders percentage, meter, or both literally", () => {
  const { statusMeterBarItem } = statusMeterHelpers();
  const usage = {
    provider: "codex",
    windows: [{ label: "weekly", utilization_pct: 29, reset_description: "6d 16h" }],
  };

  const percentage = statusMeterBarItem({ jsx: element }, usage, 75, 90, "full", "percentage");
  const meter = statusMeterBarItem({ jsx: element }, usage, 75, 90, "full", "meter");
  const both = statusMeterBarItem({ jsx: element }, usage, 75, 90, "full", "both");
  const tracks = (tree) =>
    everyElement(tree, (node) => String(node.props.className || "").includes("bg-muted"));

  assert.match(renderedText(percentage), /29%/);
  assert.equal(tracks(percentage).length, 0);
  assert.doesNotMatch(renderedText(meter), /29%/);
  assert.equal(tracks(meter).length, 1);
  assert.equal(meter.props.style.width, "170px");
  assert.match(renderedText(both), /29%/);
  assert.equal(tracks(both).length, 1);
  assert.equal(both.props.style.width, "170px");
});

test("status-bar popover opens above its bottom-bar trigger", () => {
  const { usagePopoverPosition } = statusMeterHelpers();

  assert.equal(typeof usagePopoverPosition, "function");
  const position = usagePopoverPosition({ top: 876, right: 1300, bottom: 900 }, 1440, 900, "above");
  assert.equal(position.bottom, 24);
  assert.equal(position.left, 1028);
});

test("the usage panel widens for every provider tab and stays inside the viewport", () => {
  const { usagePanelWidth, usagePopoverPosition, measureTabStripWidth } = statusMeterHelpers();

  assert.equal(usagePanelWidth(0, 1280), 272);
  assert.equal(usagePanelWidth(420, 1280), 452);
  assert.equal(usagePanelWidth(2000, 390), 374, "a narrow viewport caps the panel and wraps the tabs");
  const above = usagePopoverPosition({ top: 876, right: 1300, bottom: 900 }, 1440, 900, "above", 500);
  assert.equal(above.bottom, 24);
  assert.equal(above.left, 800);
  const nearLeft = usagePopoverPosition({ top: 40, right: 120, bottom: 70 }, 1280, 800, "below", 500);
  assert.equal(nearLeft.top, 70);
  assert.equal(nearLeft.left, 8);
  const capped = usagePopoverPosition({ top: 40, right: 380, bottom: 70 }, 390, 844, "below", 700);
  assert.equal(capped.left, 8);
  assert.equal(measureTabStripWidth(null), 0);
  assert.equal(measureTabStripWidth({ children: [{ getBoundingClientRect: () => ({ width: 80 }) }, { offsetWidth: 60 }] }), 143);
  assert.equal(measureTabStripWidth({ children: [{}] }), 0);
});

test("provider tab CSS wraps without horizontal scrolling and shows drag feedback", () => {
  const styles = topbarStyleText();
  assert.match(styles, /\.provider-usage-tabs\{[^}]*flex-wrap:wrap/);
  assert.doesNotMatch(styles, /\.provider-usage-tabs\{[^}]*overflow-x:auto/);
  assert.match(styles, /\.provider-usage-tabs button\{flex:none;cursor:default\}/);
  assert.match(styles, /\.provider-usage-tabs button\[data-dragging=true\]/);
  assert.match(styles, /\.provider-usage-tabs button\[data-drop-target=true\]/);
});

test("status contribution retries startup discovery then keeps config live", () => {
  const { statusRefreshDelay } = statusMeterHelpers();

  assert.equal(typeof statusRefreshDelay, "function");
  assert.equal(statusRefreshDelay(null), 2_000);
  assert.equal(statusRefreshDelay({ status_bar_mode: "off" }), 60_000);
  assert.equal(statusRefreshDelay({ status_bar_mode: "both" }), 60_000);
});

test("renders provider brand icons at full foreground brightness and selects tabs only on click", () => {
  const { providerIcon, tabStrip } = statusMeterHelpers();
  const selected = [];

  const icon = providerIcon(element, "codex", 13, "Codex / OpenAI");
  const tabs = tabStrip(
    { jsx: element },
    [{ provider: "claude" }, { provider: "codex" }],
    "claude",
    (provider) => selected.push(provider),
  );
  const inactiveProviderTab = tabs.children[0][1];

  assert.equal(icon.props.style.color, "var(--foreground)");
  assert.equal(icon.props.style.opacity, 1);
  assert.equal(inactiveProviderTab.props.style.opacity, 1);
  assert.equal(inactiveProviderTab.props.onMouseEnter, undefined);
  assert.equal(inactiveProviderTab.props.draggable, undefined);
  inactiveProviderTab.props.onClick();
  assert.deepEqual(selected, ["codex"]);
});

test("provider tabs drag and keyboard-reorder providers with visible feedback", () => {
  const { tabStrip } = statusMeterHelpers();
  const moved = [];
  const attributes = [];
  const node = {
    setAttribute(name, value) { attributes.push([name, value]); },
    removeAttribute(name) { attributes.push([name, null]); },
  };
  const transfer = {
    effectAllowed: "",
    dropEffect: "",
    value: "",
    setData(_type, value) { this.value = value; },
    getData() { return this.value; },
  };
  const tabs = tabStrip(
    { jsx: element },
    [{ provider: "claude" }, { provider: "codex" }, { provider: "grok" }],
    "claude",
    () => {},
    false,
    null,
    (source, target) => moved.push([source, target]),
  );
  const buttons = everyElement(tabs, (item) => item.type === "button");
  assert.equal(buttons.length, 3);
  assert.equal(buttons[0].props.draggable, true);
  assert.match(buttons[0].props.title, /Drag to reorder/);
  buttons[2].props.onDragStart({ currentTarget: node, dataTransfer: transfer });
  assert.deepEqual(attributes, [["data-dragging", "true"]]);
  buttons[0].props.onDragOver({ currentTarget: node, dataTransfer: transfer, preventDefault() {} });
  assert.ok(attributes.some(([name, value]) => name === "data-drop-target" && value === "true"));
  buttons[0].props.onDrop({ currentTarget: node, dataTransfer: transfer, preventDefault() {} });
  assert.deepEqual(moved, [["grok", "claude"]]);
  assert.ok(attributes.some(([name, value]) => name === "data-dragging" && value === null));
  buttons[1].props.onKeyDown({ altKey: true, key: "ArrowRight", preventDefault() {}, stopPropagation() {} });
  assert.deepEqual(moved.at(-1), ["codex", "grok"]);
  let prevented = 0, stopped = 0;
  buttons[0].props.onKeyDown({ altKey: true, key: "ArrowLeft", preventDefault() { prevented++; }, stopPropagation() { stopped++; } });
  assert.equal(moved.length, 2, "no move past the first provider");
  assert.equal(prevented, 1, "Alt+Left at the first tab must still cancel browser back");
  assert.equal(stopped, 1);
  buttons[2].props.onKeyDown({ altKey: true, key: "ArrowRight", preventDefault() { prevented++; }, stopPropagation() { stopped++; } });
  assert.equal(moved.length, 2, "no move past the last provider");
  assert.equal(prevented, 2, "Alt+Right at the last tab must still cancel browser forward");
  assert.equal(stopped, 2);
});

test("renders the real opencode brand mark, not the monogram fallback", () => {
  const { providerIcon } = statusMeterHelpers();
  const icon = providerIcon(element, "opencodego", 13, "OpenCode");
  assert.equal(icon.props.viewBox, "0 0 24 30", "uses the opencode logo canvas");
  assert.match(icon.props.dangerouslySetInnerHTML.__html, /fill-rule="evenodd"/);
});

test("DeepSeek has its brand mark, and DeepInfra keeps distinct letters", () => {
  const { providerIcon } = statusMeterHelpers();
  const icon = providerIcon(element, "deepseek", 13, "Deepseek");
  assert.equal(icon.type, "svg");
  assert.equal(icon.props.viewBox, "3.5 5.5 24.8 20");
  assert.equal(renderedText(providerIcon(element, "deepinfra", 13)), "Di");
});

test("Antigravity has its own provider name and brand mark", () => {
  const { providerIcon, providerPanel } = statusMeterHelpers();
  const icon = providerIcon(element, "antigravity", 13, "Antigravity");
  assert.equal(icon.props.viewBox, "0 0 100 100");
  assert.ok(icon.props.dangerouslySetInnerHTML.__html.includes("85.2843"));
  const panel = providerPanel({ jsx: element }, { provider: "antigravity", windows: [] }, 75, 90, "", () => {}, false);
  assert.match(renderedText(panel), /Antigravity/);
  assert.doesNotMatch(renderedText(panel), /Gemini/);
});

test("the Status bar and drawer qualify a Claude + GPT-only Antigravity quota", () => {
  const { statusMeterBarItem, statusMeterDrawerRow } = statusMeterHelpers();
  const usage = { provider: "antigravity", antigravity_quota_groups: [
    { label: "Claude + GPT", limits: [{ label: "Reported limit", utilization_pct: 0 }] },
  ] };
  const withLastReported = { ...usage, antigravity_last_reported: { utilization_pct: 0 } };

  for (const mode of ["percentage", "meter", "both"]) {
    const item = statusMeterBarItem({ jsx: element }, usage, 75, 90, "full", mode);
    assert.equal(renderedText(item), "");
    assert.match(item.props["aria-label"], /Gemini quota unavailable/);

    const retained = statusMeterBarItem({ jsx: element }, withLastReported, 75, 90, "compact", mode);
    assert.equal(renderedText(retained), "0%");
    assert.match(retained.props["aria-label"], /Gemini quota unavailable · Last reported usage 0%/);
    const tracks = everyElement(retained, node => String(node.props.className || "").includes("bg-muted"));
    assert.equal(tracks.length, 0);
  }

  const drawer = statusMeterDrawerRow({ jsx: element }, withLastReported, 75, 90);
  assert.match(renderedText(drawer), /Gemini quota unavailable · Last reported usage 0%/);
  const meters = everyElement(drawer, node => node.props.role === "meter");
  assert.equal(meters.length, 1);
  assert.equal(meters[0].props["aria-label"], "Claude + GPT Reported limit usage");
  assert.equal(meters[0].props["aria-valuetext"], "0% used");
});

test("provider preference persists and falls back to the first available subscription", () => {
  const { readTopBarProviderPreference, saveTopBarProviderPreference, topBarSelectedProvider } = statusMeterHelpers();
  const storage = new Map();
  const localStorage = {
    getItem(key) {
      return storage.has(key) ? storage.get(key) : null;
    },
    setItem(key, value) {
      storage.set(key, value);
    },
  };
  const providers = [{ provider: "claude" }, { provider: "grok" }];

  assert.equal(typeof readTopBarProviderPreference, "function");
  assert.equal(typeof saveTopBarProviderPreference, "function");
  assert.equal(typeof topBarSelectedProvider, "function");
  assert.equal(readTopBarProviderPreference(localStorage), "");
  saveTopBarProviderPreference("grok", localStorage);
  assert.equal(readTopBarProviderPreference(localStorage), "grok");
  assert.equal(topBarSelectedProvider(providers, "grok").provider, "grok");
  assert.equal(topBarSelectedProvider(providers, "missing").provider, "claude");
  assert.equal(topBarSelectedProvider(providers, "").provider, "claude");
});

test("provider tab order persists, reorders dragged ids, and keeps new or hidden providers", () => {
  const {
    readTopBarProviderOrder, saveTopBarProviderOrder, normalizeProviderOrder,
    orderProviders, reorderProviderPreference,
  } = statusMeterHelpers();
  const storage = new Map();
  const localStorage = {
    getItem(key) { return storage.has(key) ? storage.get(key) : null; },
    setItem(key, value) { storage.set(key, value); },
  };
  const providers = ["claude", "codex", "grok", "augment"].map((provider) => ({ provider }));

  assert.equal(JSON.stringify(readTopBarProviderOrder(localStorage)), "[]");
  storage.set("kandev-provider-usage.top-bar-provider-order", "{broken");
  assert.equal(JSON.stringify(readTopBarProviderOrder(localStorage)), "[]");
  saveTopBarProviderOrder(["grok", "", "claude", "grok", 4], localStorage);
  assert.equal(storage.get("kandev-provider-usage.top-bar-provider-order"), '["grok","claude"]');
  assert.equal(JSON.stringify(readTopBarProviderOrder(localStorage)), '["grok","claude"]');
  assert.equal(JSON.stringify(normalizeProviderOrder("grok")), "[]");
  assert.equal(orderProviders(providers, ["grok", "missing", "claude", "grok"]).map((p) => p.provider).join(","),
    "grok,claude,codex,augment");
  assert.equal(orderProviders(providers, []).map((p) => p.provider).join(","), "claude,codex,grok,augment");
  assert.equal(
    JSON.stringify(reorderProviderPreference([], ["claude", "codex", "grok"], "grok", "claude")),
    '["grok","claude","codex"]',
  );
  assert.equal(
    JSON.stringify(reorderProviderPreference(["codex", "hidden"], ["claude", "codex", "grok"], "grok", "codex")),
    '["grok","codex","claude","hidden"]',
  );
  assert.equal(
    JSON.stringify(reorderProviderPreference(["codex", "claude"], ["claude", "codex"], "missing", "claude")),
    '["codex","claude"]',
  );
});

test("status display defaults to the user-selected subscription", () => {
  const { statusMeterProviders } = statusMeterHelpers();
  const providers = [{ provider: "claude" }, { provider: "grok" }];
  assert.equal(statusMeterProviders({ providers, current_provider: "claude" }, "grok")[0].provider, "grok");
  assert.equal(statusMeterProviders({ providers }, "").length, 1);
  assert.equal(statusMeterProviders({ providers, status_bar_providers: ["all"] }, "grok").length, 2);
});

test("uses matching type geometry for percentage and reset countdown", () => {
  const { statusMeterBarItem } = statusMeterHelpers();
  const item = statusMeterBarItem(
    { jsx: element },
    {
      provider: "codex",
      windows: [{ label: "weekly", utilization_pct: 29, reset_description: "6d 16h" }],
    },
    75,
    90,
    "full",
    "both",
  );
  const reset = item.children.at(-1);

  assert.match(reset.props.className, /text-\[11px\]/);
  assert.match(reset.props.className, /font-medium/);
  assert.equal(reset.props.style.display, "inline-flex");
  assert.equal(reset.props.style.alignItems, "center");
  assert.equal(reset.props.style.alignSelf, "stretch");
  assert.equal(reset.props.style.lineHeight, 1);
});

test("settings status card explains a failed codexbar install, not just its error", () => {
  const { codexbarRow } = statusMeterHelpers();
  const row = codexbarRow(element, {
    installed: false,
    source: "download",
    stage: "resolve",
    error: "downloading codexbar: unexpected status 403 fetching https://github.com/…",
    hint: "The one-time download of codexbar v0.45.2 failed. Check this host's outbound access to github.com.",
  });
  const text = renderedText(row);

  assert.match(text, /source: download/, "shows which resolution path was tried");
  assert.match(text, /unexpected status 403/, "keeps the raw cause");
  assert.match(text, /outbound access to github\.com/, "adds the operator's next step");
  assert.match(text, /missing/, "resolution failure reads as missing");
});

test("settings status card separates a broken binary from a missing one", () => {
  const { codexbarRow } = statusMeterHelpers();
  const probeFailure = codexbarRow(element, {
    installed: false,
    source: "settings",
    stage: "probe",
    command: "/opt/codexbar",
    error: "exit status 1: config file is corrupt",
    hint: 'Check that the path exists and is executable, or clear the field in "codexbar · CLI command".',
  });
  const working = codexbarRow(element, {
    installed: true,
    source: "path",
    version: "0.45.2",
    command: "/usr/local/bin/codexbar",
  });

  const failureText = renderedText(probeFailure);
  assert.match(failureText, /not working/, "a binary that exists but fails is not 'missing'");
  assert.match(failureText, /\/opt\/codexbar/, "names the command it ran");
  assert.match(failureText, /config file is corrupt/, "surfaces stderr from the failed probe");

  const workingText = renderedText(working);
  assert.match(workingText, /v0\.45\.2 · source: PATH/);
  assert.match(workingText, /\/usr\/local\/bin\/codexbar/, "shows which binary is in use");
  assert.doesNotMatch(workingText, /missing|not working/);
});

test("hover panel repeats the codexbar failure reason", () => {
  const { codexbarProblem } = statusMeterHelpers();

  assert.equal(codexbarProblem({ installed: true, version: "0.45.2" }), "");
  assert.equal(codexbarProblem(null), "");
  assert.equal(codexbarProblem({ installed: false, error: "raw", hint: "do this" }), "do this");
  assert.equal(codexbarProblem({ installed: false, error: "raw" }), "raw", "falls back to the raw error");
});

test("the omp card groups each account's limits under its name", () => {
  const { providerPanel, statusMeterDetail, statusMeterDrawerRow } = statusMeterHelpers();
  const host = { jsx: element, ui: { Button: "button" } };
  const now = new Date().toISOString(), earlier = new Date(Date.now() - 2 * 3600e3).toISOString();
  const soon = new Date(Date.now() + 90 * 60e3).toISOString();
  const usage = { provider: "omp", source: "omp", fetched_at: now, accounts: ["Claude · a@example.com", "Kiro"], detail_warning: "omp could not read 1 of 3 accounts.", windows: [
    { account: 1, fetched_at: now, label: "Claude 5-hour", account_label: "5-hour", utilization_pct: 90, pace: { summary: "40% in deficit" } },
    { account: 1, fetched_at: now, label: "Claude Opus", account_label: "Opus", utilization_pct: 99, scoped: true },
    { account: 2, fetched_at: earlier, label: "Kiro Bonus", account_label: "Bonus", utilization_pct: 20, reset_at: soon, reset_verb: "expires" },
    { account: 3, fetched_at: now, label: "Account limit", utilization_pct: 0, usage_unknown: true, limit_reached: true },
  ] };
  const accounts = tree => everyElement(tree, node => node.props && node.props["data-usage-account"]).map(renderedText);
  for (const tree of [providerPanel(host, usage, 75, 90), statusMeterDrawerRow(host, usage, 75, 90)]) {
    assert.equal(accounts(tree).length, 3);
    assert.match(accounts(tree)[0], /^\s*Claude · a@example\.com\s*5-hour.*Opus/s, "all of an account's limits are below its name");
    assert.match(accounts(tree)[1], /^\s*Kiro · updated 2h ago\s*Bonus/);
    assert.match(accounts(tree)[2], /^\s*Account 3\s*Account limit/);
    const text = renderedText(tree);
    assert.match(text, /40% in deficit/);
    assert.match(text, /expires in 1h/);
    assert.match(text, /could not read 1 of 3 accounts/);
    assert.match(text, /Account limitLimit reached/);
    assert.equal(everyElement(tree, node => node.props && node.props.role === "meter").length >= 3, true);
  }
  assert.equal(everyElement(providerPanel(host, usage, 75, 90), node => node.props && node.props.role === "meter").length, 3, "an unknown percentage has no meter");
  const detail = statusMeterDetail(usage, true);
  assert.equal(detail.pct, 90, "an extra limit does not set the headline of an account that has others");
  assert.equal(detail.label, "Claude 5-hour", "the headline names the provider");
});

test("each omp account has its provider's icon", () => {
  const { providerIcon, providerPanel, statusMeterDrawerRow } = statusMeterHelpers();
  const host = { jsx: element, ui: { Button: "button" } };
  const icons = tree => everyElement(tree, node => node.props && node.props.dangerouslySetInnerHTML).map(node => node.props.dangerouslySetInnerHTML.__html);
  const windows = [1, 2, 3, 4].map(account => ({ account, label: "weekly", utilization_pct: 1 }));
  const usage = { provider: "omp", accounts: ["Claude · a@example.com", "Codex", "my-ext"], account_providers: ["anthropic", "openai-codex", "my-ext"], windows };
  for (const tree of [providerPanel(host, usage, 75, 90), statusMeterDrawerRow(host, usage, 75, 90)]) {
    const boxes = everyElement(tree, node => node.props && node.props["data-usage-account"]);
    assert.deepEqual(boxes.slice(0, 2).map(icons), [icons(providerIcon(element, "claude", 14)), icons(providerIcon(element, "codex", 14))]);
    assert.match(renderedText(boxes[2]), /^\s*My\s*my-ext/, "an extension has its initials");
    assert.match(renderedText(boxes[3]), /^\s*Account 4/);
  }
});

test("omp's own verdict decides when a limit is reached", () => {
  const { providerPanel, statusMeterDetail, toolbarQuotaWarning } = statusMeterHelpers();
  const host = { jsx: element, ui: { Button: "button" } };
  for (const [pct, limit_reached, tone, warning, tag] of [
    [90, true, "danger", /Spend cap limit reached$/, true],
    [50, true, "danger", /Spend cap limit reached$/, true],
    [100, false, "warning", /Spend cap at 100%$/, false],
    [90, false, "warning", /limit nearly reached$/, false],
    [50, false, null, null, false],
    [100, undefined, "danger", /limit reached$/, true],
  ]) {
    const usage = { provider: "omp", accounts: ["Codex"], windows: [{ account: 1, label: "Spend cap", utilization_pct: pct, limit_reached }] };
    const detail = statusMeterDetail(usage, true), shown = toolbarQuotaWarning(usage, detail, 75);
    assert.equal(detail.pct, pct, "the headline stays the percentage");
    assert.equal(shown && shown.tone, tone);
    if (warning) assert.match(shown.text, warning);
    assert.equal(/Limit reached/.test(renderedText(providerPanel(host, usage, 75, 90))), tag, pct + " " + limit_reached);
  }
  for (const [limit_reached, detail, expected] of [[true, "$10.00 left", /USDLimit reached\s*\$10\.00 left/], [false, "$10.00 left", /USD\s*\$10\.00 left/], [true, undefined, /USDLimit reached\s*$/], [false, undefined, /USD\s*Usage unknown/]]) {
    const balance = { provider: "omp", accounts: ["Venice"], windows: [{ account: 1, label: "USD", utilization_pct: 0, usage_unknown: true, limit_reached, detail }] };
    assert.match(renderedText(everyElement(providerPanel(host, balance, 75, 90), node => node.props && node.props["data-usage-account"])[0]), expected);
  }
});

test("an exceeded omp limit shows its real percentage", () => {
  const { statusMeterDetail, toolbarQuotaWarning } = statusMeterHelpers();
  const shown = provider => {
    const usage = { provider, windows: [{ label: "Credits", utilization_pct: 125, limit_reached: provider === "omp" ? false : undefined }] };
    const detail = statusMeterDetail(usage, true);
    return [detail.pct, detail.compactText, detail.used, detail.remaining, toolbarQuotaWarning(usage, detail, 75).text];
  };
  assert.deepEqual(shown("omp"), [100, "125%", "125% used", "0% remaining", "omp Credits at 125%"]);
  assert.deepEqual(shown("claude"), [100, "100%", "100% used", "0% remaining", "Claude Credits limit reached"]);
});

test("omp usage without a percentage is not called unavailable", () => {
  const { statusMeterDrawerRow, tabStrip } = statusMeterHelpers();
  const host = { jsx: element };
  const usage = { provider: "omp", accounts: ["Claude"], windows: [{ account: 1, label: "Claude Extra Usage", utilization_pct: 0, usage_unknown: true, detail: "$83.46 used" }] };
  const drawer = renderedText(statusMeterDrawerRow(host, usage, 75, 90));
  assert.match(drawer, /\$83\.46 used/);
  assert.doesNotMatch(drawer, /unavailable|0%/i);
  const labels = everyElement(tabStrip(host, [usage, { provider: "claude", windows: [] }], "omp", () => {}, true), node => node.type === "button").map(node => node.props["aria-label"]);
  assert.match(labels[0], /No current percentage$/);
  assert.match(labels[1], /Usage unavailable$/);
});

test("an ended omp window never leads over a current one", () => {
  const now = Date.parse("2026-12-24T12:00:00Z");
  const { statusMeterDetail, statusMeterBarItem, statusMeterDrawerRow } = statusMeterHelpers(now);
  const host = { jsx: element };
  const windows = [
    { account: 1, label: "Claude 5-hour", utilization_pct: 100, reset_at: "2026-12-24T11:50:00Z", limit_reached: false },
    { account: 2, label: "Codex weekly", utilization_pct: 20, reset_at: "2026-12-25T12:00:00Z", limit_reached: false },
  ];
  const omp = { provider: "omp", accounts: ["Claude", "Codex"], windows };
  assert.equal(statusMeterDetail(omp).pct, 20, "Settings summary");
  assert.match(statusMeterBarItem(host, omp, 75, 90, "full", "both").props["aria-label"], /Codex weekly · 20% used/);
  const drawer = statusMeterDrawerRow(host, omp, 75, 90);
  assert.match(drawer.props["aria-label"], /Codex weekly · 20% used/);
  assert.match(renderedText(drawer), /100% used/, "the old reading stays in its account");
  assert.equal(statusMeterDetail({ provider: "claude", windows }).pct, 100, "other providers keep their rule");
});

test("omp accounts show saved resets exactly as the Codex card does", () => {
  const { providerPanel, statusMeterDrawerRow } = statusMeterHelpers(resetCreditNow);
  const host = { jsx: element, ui: { Button: "button" } };
  const reset_credits = { available_count: 1, credits: [{ status: "available", expires_at: new Date(resetCreditNow + 36e5).toISOString() }] };
  const panels = tree => everyElement(tree, node => node.props && node.props["aria-label"] === "Manual resets");
  const codex = panels(providerPanel(host, { provider: "codex", windows: [], reset_credits }, 75, 90));
  const omp = { provider: "omp", accounts: ["Claude", "Codex"], account_reset_credits: [null, reset_credits],
    windows: [{ account: 1, label: "weekly", utilization_pct: 1 }, { account: 2, label: "weekly", utilization_pct: 1 }] };
  assert.equal(codex.length, 1);
  for (const tree of [providerPanel(host, omp, 75, 90), statusMeterDrawerRow(host, omp, 75, 90)]) {
    assert.deepEqual(JSON.stringify(panels(tree)), JSON.stringify(codex));
    const accounts = everyElement(tree, node => node.props && node.props["data-usage-account"]);
    assert.deepEqual(accounts.map(account => panels(account).length), [0, 1], "below the account that has them");
  }
});

test("repeated initialize/destroy removes shared styles without duplicating them", () => {
  let plugin;
  const styles = new Map();
  const head = {
    appendChild(style) { style.parentNode = head; styles.set(style.id, style); },
    removeChild(style) { styles.delete(style.id); },
  };
  vm.runInNewContext(bundleSource(), {
    window: { registerKandevPlugin(_id, definition) { plugin = definition; } },
    document: { head, createElement: () => ({}), getElementById: id => styles.get(id) },
  });
  for (let cycle = 0; cycle < 2; cycle++) {
    plugin.initialize({ registerComponent() {} }, {});
    plugin.initialize({ registerComponent() {} }, {});
    assert.equal(styles.size, 1);
    plugin.destroy();
    assert.equal(styles.size, 0);
  }
});

test("mobile menu pill reserves room only on the legacy host Button", () => {
  assert.match(topbarStyleText(), /\.provider-usage-menu #provider-usage-topbar\[data-provider-usage-legacy=true\]\[data-provider-usage-mode=pill\]\{min-width:72px!important\}/);
});

test("Cursor Daily Usage shows today's dollars in desktop and phone details", () => {
  const { providerPanel, statusMeterDrawerRow, statusMeterDetail } = statusMeterHelpers(cursorDetailNow);
  for (const amount of [12.34, 0, null]) {
    const usage = cursorDetailFixture();
    if (amount !== null) usage.daily_usage = { used: amount, currency: "USD", start_at: "2026-09-10T00:00:00Z", end_at: "2026-09-11T00:00:00Z" };
    for (const tree of [providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false), statusMeterDrawerRow({ jsx: element }, usage, 75, 90)]) {
      assert.match(renderedText(tree), amount === null ? /Daily UsageNot reported/ : new RegExp("Daily Usage\\$" + amount.toFixed(2).replace(".", "\\.") + " spentToday · UTC"));
    }
    assert.equal(statusMeterDetail(usage).pct, 27);
  }
});

test("Cursor Daily Usage copy is localized with an English fallback", () => {
  const { providerPanel, statusMeterDrawerRow, translations } = statusMeterHelpers(cursorDetailNow);
  const portuguese = { t: (key, options) => translations["pt-pt"][key] || options.defaultValue };
  const usage = { ...cursorDetailFixture(), daily_usage: { used: 12.34, currency: "USD", start_at: "2026-09-10T00:00:00Z", end_at: "2026-09-11T00:00:00Z" } };
  for (const tree of [
    providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, portuguese),
    statusMeterDrawerRow({ jsx: element }, usage, 75, 90, portuguese),
  ]) {
    assert.match(renderedText(tree), /Utilização diária.*12\.34 gastosHoje · UTC/);
  }
  const missing = { ...usage, daily_usage: undefined };
  const fallback = providerPanel({ jsx: element }, missing, 75, 90, "", () => {}, false);
  assert.match(renderedText(fallback), /Daily UsageNot reportedToday · UTC/);
});

test("Cursor daily spend from yesterday is not presented as today's spend", () => {
  const { providerPanel } = statusMeterHelpers(cursorDetailNow);
  const usage = { ...cursorDetailFixture(), daily_usage: { used: 12.34, currency: "USD", start_at: "2026-09-09T00:00:00Z", end_at: "2026-09-10T00:00:00Z" } };
  const text = renderedText(providerPanel({ jsx: element }, usage, 75, 90, "", () => {}, false));
  assert.match(text, /Daily UsageNot reported/);
  assert.doesNotMatch(text, /\$12\.34/);
});
