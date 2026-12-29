import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

// Exercise the registered component with deterministic hooks, requests and timers.
// No provider CLI, browser storage, or real clock is used.
function mount(slot = "main-top-bar", slotProps, saved = "", options = {}) {
  const hooks = [], pending = [], intervals = new Map(), timeouts = new Map();
  const registrations = new Map();
  let definition, cursor = 0, timerID = 0, writes = 0;
  let now = options.now ?? Date.now();
  const deadlines = new Map();
  function HostAction() {}
  const React = {
    useState(initial) {
      const i = cursor++;
      if (!(i in hooks)) hooks[i] = typeof initial === "function" ? initial() : initial;
      return [hooks[i], value => { writes++; hooks[i] = typeof value === "function" ? value(hooks[i]) : value; }];
    },
    useRef(initial) {
      const i = cursor++;
      return hooks[i] ||= { current: initial };
    },
    useEffect(effect, deps) {
      const i = cursor++, old = hooks[i];
      if (!old || deps.some((value, n) => value !== old.deps[n])) {
        old?.cleanup?.();
        hooks[i] = { deps };
        pending.push(() => { hooks[i].cleanup = effect(); });
      }
    },
  };
  const requests = [];
  const ui = { Button: "button", Card: "article" };
  if (options.actionsSupported !== false) ui.Action = HostAction;
  if (options.popoverSupported) Object.assign(ui, { Popover: "popover", PopoverAnchor: "popover-anchor", PopoverContent: "popover-content" });
  const translationCalls = [];
  const translationCatalogs = {};
  const host = {
    React,
    jsx: (type, props, ...children) => ({
      type,
      props: props || {},
      children: type === HostAction ? [props?.text] : children,
    }),
    ui,
    navigate: options.navigate,
    api: { fetch(url, init) { return new Promise((resolve, reject) => requests.push({ url, init, resolve: (data, ok = true) => resolve({ ok, json: () => Promise.resolve(data) }), reject })); } },
  };
  if (options.i18nLocale) {
    host.i18n = {
      useTranslation() {
        return {
          t(key, args) {
            translationCalls.push({ key, defaultValue: args?.defaultValue });
            return translationCatalogs[options.i18nLocale]?.[key]
              || translationCatalogs.en?.[key]
              || args?.defaultValue
              || key;
          },
        };
      },
    };
  }
  const source = readFileSync(new URL("../ui/bundle.js", import.meta.url), "utf8");
  vm.runInNewContext(source + (slot === "cursor-team-settings" ? "\nwindow.registerTestComponent(makeCursorTeamSettings);" : ""), {
    fetch: host.api.fetch,
    AbortController,
    Date: class extends Date { static now() { return now; } },
    window: { registerKandevPlugin(_id, plugin) { definition = plugin; },
      registerTestComponent(factory) { registrations.set(slot, factory(host)); },
      localStorage: { getItem: () => saved, setItem: (_key, value) => { saved = value; } }, innerWidth: 390, innerHeight: 844 },
    setInterval: fn => { intervals.set(++timerID, fn); return timerID; }, clearInterval: id => intervals.delete(id),
    setTimeout: (fn, delay) => { timeouts.set(++timerID, fn); deadlines.set(timerID, now + delay); return timerID; },
    clearTimeout: id => { timeouts.delete(id); deadlines.delete(id); },
  });
  const registry = {
    registerComponent: (name, component) => registrations.set(name, component),
  };
  if (options.translationRegistrationSupported !== false) {
    registry.registerTranslations = catalogs => Object.assign(translationCatalogs, catalogs);
  }
  definition.initialize(registry, host);
  assert.ok(registrations.has(slot), `${slot} is registered`);
  function render(nextProps = slotProps) {
    slotProps = nextProps;
    cursor = 0;
    const tree = registrations.get(slot)({ slotProps, onSaved: slotProps?.onSaved });
    if (tree?.props.ref) tree.props.ref.current = { getBoundingClientRect: () => ({ top: 20, bottom: 48, right: 380 }) };
    if (options.effectsAt) { now = options.effectsAt; options.effectsAt = 0; }
    pending.splice(0).forEach(fn => fn());
    return tree;
  }
  return { render, requests, intervals, timeouts, registrations,
    advanceTo(at) {
      now = at;
      for (const [id, deadline] of deadlines) {
        if (deadline > now) continue;
        const fn = timeouts.get(id);
        timeouts.delete(id); deadlines.delete(id);
        fn?.();
      }
    },
    Action: ui.Action,
    translationCalls,
    translationCatalogs,
    get saved() { return saved; }, get writes() { return writes; },
    unmount() { hooks.forEach(hook => hook?.cleanup?.()); },
  };
}
function nodes(tree, predicate) {
  if (Array.isArray(tree)) return tree.flatMap(child => nodes(child, predicate));
  if (!tree || typeof tree !== "object") return [];
  return [...(predicate(tree) ? [tree] : []), ...nodes(tree.children, predicate)];
}
function text(tree) {
  if (Array.isArray(tree)) return tree.map(text).join("");
  if (tree == null || typeof tree === "boolean") return "";
  return typeof tree === "object" ? text(tree.children) : String(tree);
}
const snapshot = { providers: [
  { provider: "claude", windows: [{ utilization_pct: 17 }] },
  { provider: "codex", windows: [{ utilization_pct: 61 }] },
] };
const flush = () => new Promise(resolve => setImmediate(resolve));
const trigger = tree => nodes(tree, n => n.props.id === "provider-usage-topbar")[0];

async function loadSettings(app, data, config = {}) {
  app.render();
  app.requests.find(r => r.url === "webhooks/providers").resolve(data);
  app.requests.find(r => r.url === "config").resolve({ config });
  app.requests.find(r => r.url === "webhooks/discovery").resolve({ detected_providers: data.detected_providers || [] });
  await flush();
  return app.render();
}

test("Devin settings show CodexBar authentication guidance and preserve its diagnostic", async () => {
  const app = mount("plugin-settings");
  const report = {
    ...snapshot,
    providers: [],
    detected_providers: [{ provider: "devin", via: "configuration" }],
    unavailable: [{
      provider: "devin",
      kind: "not_configured",
      code: "devin_authorization",
      message: "Error: selected source requires web support and is only supported on macOS.",
      setup: { hint: "CodexBar browser import is macOS-only. Configure manual auth in the CodexBar config used by Kandev." },
    }],
  };
  const tree = await loadSettings(app, report);
  const section = nodes(tree, n => n.props["data-provider-settings"] === "devin")[0];
  assert.ok(section);
  assert.match(text(section), /Needs setup/);
  assert.match(text(section), /Configure Devin authentication in CodexBar/);
  assert.match(text(section), /manual auth in the CodexBar config/);
  assert.match(text(section), /only supported on macOS/, "the original CLI diagnostic stays available in Connection details");
  app.unmount();
});
const settingsInput = (tree, key) => nodes(tree, n => n.props.id === "provider-setting-" + key)[0];
const saveSettings = tree => nodes(tree, n => n.type === "button" && text(n) === "Save settings")[0];

test("settings defaults to following the active session and honors a saved Off choice", async () => {
  for (const [config, expected] of [[{}, "on"], [{ display_follow_session: "off" }, "off"]]) {
    const app = mount("plugin-settings");
    const tree = await loadSettings(app, snapshot, config);
    assert.equal(settingsInput(tree, "display_follow_session").props.value, expected);
    app.unmount();
  }
});

function providerActions(tree) {
  const [actions] = nodes(tree, n => n.props.className === "provider-settings-actions");
  return nodes(actions, n => n.type === "button");
}

// @covers AC-PLUGINS-SETTINGS-008.2
test("settings offers one primary rescan after an empty scan and after a discovery failure", async () => {
  const app = mount("plugin-settings");
  let tree = app.render();
  assert.deepEqual(providerActions(tree).map(text), ["Scanning…"]);
  assert.equal(providerActions(tree)[0].props.disabled, true);
  app.requests.find(r => r.url === "webhooks/providers").resolve({ providers: [] });
  app.requests.find(r => r.url === "config").resolve({ config: {} });
  app.requests.find(r => r.url === "webhooks/discovery").resolve({ detected_providers: [] });
  await flush();

  tree = app.render();
  assert.match(text(tree), /No providers detected/);
  assert.deepEqual(providerActions(tree).map(text), ["Rescan providers"]);
  const [rescan] = providerActions(tree);
  assert.equal(rescan.props.variant, "default");
  assert.equal(rescan.props.disabled, false);
  const count = app.requests.length;
  rescan.props.onClick();
  assert.deepEqual(app.requests.slice(count).map(r => r.url), ["webhooks/discovery"]);
  tree = app.render();
  assert.deepEqual(providerActions(tree).map(text), ["Scanning…"]);
  assert.equal(providerActions(tree)[0].props.disabled, true);

  app.requests.at(-1).resolve({ error: "Scan unavailable" }, false);
  await flush();
  tree = app.render();
  assert.ok(nodes(tree, n => n.props.role === "alert" && text(n) === "Scan unavailable").length);
  assert.deepEqual(providerActions(tree).map(text), ["Rescan providers"]);
  const [retry] = providerActions(tree);
  assert.equal(retry.props.variant, "default");
  assert.equal(retry.props.disabled, false);
  retry.props.onClick();
  assert.equal(app.requests.at(-1).url, "webhooks/discovery");
  app.requests.at(-1).resolve({ detected_providers: [{ provider: "codex", via: "cli" }] });
  await flush();
  tree = app.render();
  assert.doesNotMatch(text(tree), /No providers detected|Scan unavailable/);
  assert.ok(nodes(tree, n => n.props["data-provider-settings"] === "codex").length);
  assert.deepEqual(providerActions(tree).map(text), ["Refresh usage", "Rescan providers"]);
  app.unmount();
});

test("settings is usable while remote usage is still pending and rescan stays local", async () => {
  const app = mount("plugin-settings"); app.render();
  app.requests.find(r => r.url === "webhooks/discovery").resolve({ detected_providers: [{ provider: "codex", via: "cli" }, { provider: "augment", via: "cli" }] });
  app.requests.find(r => r.url === "config").resolve({ config: {} }); await flush();
  let tree = app.render();
  assert.equal(tree.props["data-ready"], true);
  assert.ok(settingsInput(tree, "augment_api_token"));
  assert.match(text(tree), /Checking usage/);
  assert.match(text(tree), /Analytics API token/);
  const count = app.requests.length;
  [...app.intervals.values()][0]();
  assert.equal(app.requests.length, count, "background timers must not queue duplicate slow requests");
  assert.deepEqual(providerActions(tree).map(text), ["Checking usage…", "Rescan providers"]);
  providerActions(tree)[1].props.onClick();
  assert.equal(app.requests.at(-1).url, "webhooks/discovery");
  app.requests.at(-1).resolve({ error: "Scan unavailable" }, false); await flush();
  tree = app.render();
  assert.ok(settingsInput(tree, "augment_api_token"), "a failed scan keeps previously detected providers");
  assert.deepEqual(providerActions(tree).map(n => [text(n), n.props.variant]), [
    ["Rescan providers", "default"],
    ["Checking usage…", "outline"],
  ]);
  assert.equal(providerActions(tree)[0].props.disabled, false);
  settingsInput(tree, "codexbar_poll_minutes").props.onChange({ target: { value: "7" } });
  tree = app.render();
  assert.equal(saveSettings(tree).props.disabled, false);
  app.unmount();
  const writes = app.writes;
  app.requests.find(r => r.url === "webhooks/providers").resolve(snapshot); await flush();
  assert.equal(app.writes, writes);
});

// @covers AC-PLUGINS-SETTINGS-008.2
test("provider sections show quota summaries, reset times and source without losing controls", async () => {
  const app = mount("plugin-settings");
  const tree = await loadSettings(app, { providers: [{ provider: "codex", plan: "pro", source: "oauth", fetched_at: new Date().toISOString(), windows: [
    { label: "5-hour", utilization_pct: 18, reset_description: "Resets in 3 hours" },
    { label: "weekly", utilization_pct: 37, reset_description: "Resets in 4 days" },
  ] }] });
  const section = nodes(tree, n => n.props["data-provider-settings"] === "codex")[0];
  const summary = nodes(section, n => n.type === "summary")[0];
  assert.match(text(summary), /37% used/);
  assert.match(text(summary), /Pro/);
  assert.match(text(section), /Resets in 4 days/);
  assert.match(text(section), /OAuth/);
  assert.equal(nodes(section, n => n.props.role === "meter").length, 2);
  assert.equal(nodes(section, n => n.props.type === "checkbox").length, 1);
  const [refresh, rescan] = providerActions(tree);
  assert.deepEqual([text(refresh), refresh.props.variant], ["Refresh usage", "default"]);
  assert.deepEqual([text(rescan), rescan.props.variant], ["Rescan providers", "outline"]);
  refresh.props.onClick();
  assert.equal(app.requests.at(-1).url, "webhooks/providers?refresh=1");
  assert.equal(providerActions(app.render())[0].props.disabled, true);
  app.unmount();
});

test("the top bar and tabs show a balance as an amount and flag one that cannot be spent", async () => {
  const render = async (balance, tab_percentage = true) => {
    const app = mount("main-top-bar", undefined, "deepseek");
    app.render();
    app.requests[0].resolve({ tab_percentage, warn_threshold: 75, providers: [
      ...snapshot.providers, { provider: "deepseek", windows: [], balance },
    ] }); await flush();
    trigger(app.render()).props.onClick();
    const tree = app.render();
    const tab = nodes(tree, n => n.type === "button" && /^Deepseek/.test(n.props["aria-label"] || ""))[0];
    app.unmount();
    return { action: trigger(tree).props, tab };
  };
  const positive = await render({ amount: "$6.14", status: "available" });
  assert.equal(positive.action.text, "$6.14");
  assert.equal(positive.action.tone, undefined);
  assert.equal(positive.action.label, "Provider usage · Deepseek · $6.14");
  assert.equal(text(positive.tab), "$6.14");
  assert.equal(positive.tab.props["aria-label"], "Deepseek · $6.14");
  const empty = await render({ amount: "$0.00", status: "empty" });
  assert.equal(empty.action.text, "$0.00");
  assert.equal(empty.action.tone, "danger");
  assert.match(empty.action.label, /No balance left/);
  assert.match(empty.tab.props["aria-label"], /No balance left/);
  const unusable = await render({ status: "unusable" });
  assert.equal(unusable.action.text, "Unusable");
  assert.equal(unusable.action.label, "Provider usage · Deepseek: Unusable");
  assert.equal(unusable.action.tone, "danger");
  // Two providers get name tabs by default; the state must still be there.
  const name = tab => nodes(tab, n => n.type === "span").at(-1);
  const named = (await render({ amount: "$6.14", status: "available" }, false)).tab;
  assert.equal(named.props["aria-label"], "Deepseek · $6.14");
  assert.equal(text(name(named)), "Deepseek");
  assert.equal(name(named).props.style.color, undefined);
  const namedEmpty = (await render({ amount: "$0.00", status: "empty" }, false)).tab;
  assert.equal(namedEmpty.props["aria-label"], "Deepseek · $0.00 · No balance left");
  assert.equal(text(name(namedEmpty)), "Deepseek");
  assert.equal(name(namedEmpty).props.style.color, name(empty.tab).props.style.color);
  assert.ok(name(namedEmpty).props.style.color);
});

test("settings show a balance amount, keep the bar when the server sends no balance, and save the choice", async () => {
  const app = mount("plugin-settings");
  const section = tree => nodes(tree, n => n.props["data-provider-settings"] === "deepseek")[0];
  const meters = tree => nodes(tree, n => n.props.role === "meter" || n.props.className === "provider-settings-preview-track");
  let tree = await loadSettings(app, { providers: [{ provider: "deepseek", source: "api", windows: [], balance: {
    amount: "$6.14", status: "available", rows: [{ label: "Paid", value: "$5.00" }, { label: "Granted", value: "$1.14" }],
  } }] });
  assert.match(text(nodes(section(tree), n => n.type === "summary")[0]), /\$6\.14 · Balance/);
  assert.match(text(section(tree)), /Paid\$5\.00Granted\$1\.14/);
  assert.doesNotMatch(text(section(tree)), /%/);
  assert.equal(meters(section(tree)).length, 0);
  assert.equal(settingsInput(tree, "display_balance").props.value, "amount");
  settingsInput(tree, "display_balance").props.onChange({ target: { value: "bar" } });
  saveSettings(app.render()).props.onClick();
  app.requests.at(-1).resolve({ config: { unrelated: "keep" } }); await flush();
  assert.deepEqual(JSON.parse(app.requests.at(-1).init.body).config, { unrelated: "keep", display_balance: "bar" });
  app.requests.at(-1).resolve({ updated: true }); await flush();
  app.requests.at(-1).resolve({ providers: [{ provider: "deepseek", source: "api", windows: [
    { label: "Primary", utilization_pct: 0, reset_description: "$6.14 (Paid: $5.00 / Granted: $1.14)" },
  ] }] }); await flush();
  tree = app.render();
  assert.match(text(section(tree)), /0% used/);
  assert.equal(meters(section(tree)).length, 2);
  app.unmount();
});

test("Copilot settings show exact credits and save an allowance without losing other settings", async () => {
  const app = mount("plugin-settings");
  const config = { unrelated: "keep", cursor_cookie_header: "********" };
  let tree = await loadSettings(app, { providers: [{ provider: "copilot", windows: [],
    copilot_credits: { used: 3313, allowance: 25000, allowance_source: "codexbar" } }] }, config);
  const section = nodes(tree, n => n.props["data-provider-settings"] === "copilot")[0];
  assert.match(text(section), /3,313 \/ 25,000 AI credits/);
  settingsInput(tree, "copilot_monthly_credits").props.onChange({ target: { value: "25000" } });
  tree = app.render();
  saveSettings(tree).props.onClick();
  app.requests.at(-1).resolve({ config }); await flush();
  assert.deepEqual(JSON.parse(app.requests.at(-1).init.body).config, { ...config, copilot_monthly_credits: 25000 });
  app.unmount();
});

test("saving releases a slow usage read before the host restarts and ignores its late response", async () => {
  const app = mount("plugin-settings"); app.render();
  const pendingUsage = app.requests.find(r => r.url === "webhooks/providers");
  app.requests.find(r => r.url === "webhooks/discovery").resolve({ detected_providers: [{ provider: "codex", via: "cli" }] });
  app.requests.find(r => r.url === "config").resolve({ config: {} }); await flush();
  settingsInput(app.render(), "codexbar_poll_minutes").props.onChange({ target: { value: "7" } });
  saveSettings(app.render()).props.onClick();
  assert.equal(pendingUsage.init.signal.aborted, true, "a pending webhook must not hold the host's restart lock");
  const read = app.requests.at(-1), count = app.requests.length;
  [...app.intervals.values()][0]();
  assert.equal(app.requests.length, count, "do not start another read during the save");
  pendingUsage.resolve({ providers: [{ provider: "codex", plan: "stale" }] }); await flush();
  assert.doesNotMatch(text(app.render()), /stale/);
  read.resolve({ config: {} }); await flush();
  app.requests.at(-1).resolve({ updated: true }); await flush();
  const refreshed = app.requests.at(-1);
  assert.equal(refreshed.url, "webhooks/providers");
  assert.equal(refreshed.init.signal.aborted, false);
  refreshed.resolve(snapshot); await flush();
  assert.match(text(app.render()), /Settings saved/);
  assert.equal(settingsInput(app.render(), "codexbar_poll_minutes").props.value, "7");
  app.unmount();
});

test("a failed CLI update clears an interrupted usage check and allows retry", async () => {
  const app = mount("plugin-settings");
  await loadSettings(app, { ...snapshot, codexbar: { installed: true, source: "download" } });
  [...app.intervals.values()][0]();
  const pendingUsage = app.requests.at(-1);
  nodes(app.render(), n => n.type === "button" && text(n) === "Update CodexBar")[0].props.onClick();
  app.requests.at(-1).reject(new Error("Update unavailable")); await flush();
  const tree = app.render();
  assert.equal(nodes(tree, n => n.type === "button" && text(n) === "Refresh usage")[0].props.disabled, false);
  pendingUsage.resolve({ providers: [] }); await flush();
  assert.equal(nodes(app.render(), n => n.props["data-provider-settings"]).length, 2);
  app.unmount();
});

test("settings groups only discovered providers, keeping a signed-out installed provider", async () => {
  const app = mount("plugin-settings");
  const tree = await loadSettings(app, {
    ...snapshot, detected_providers: [{ provider: "cursor", via: "app" }, { provider: "copilot", via: "cli" }],
    unavailable: [{ provider: "copilot", message: "Sign in to Copilot" }, { provider: "augment", message: "Not installed" }],
  }, { cursor_cookie_header: "********" });
  const sections = nodes(tree, n => n.props["data-provider-settings"]);
  assert.deepEqual(sections.map(n => n.props["data-provider-settings"]), ["claude", "codex", "cursor", "copilot"]);
  assert.equal(nodes(tree, n => n.type === "function").length, 0);
  assert.ok(settingsInput(sections.find(n => n.props["data-provider-settings"] === "cursor"), "cursor_cookie_header"));
  assert.equal(settingsInput(sections.find(n => n.props["data-provider-settings"] === "cursor"), "cursor_agent_keychain").props.value, "off");
  assert.match(text(sections.find(n => n.props["data-provider-settings"] === "copilot")), /Sign in to Copilot/);
  assert.equal(settingsInput(tree, "augment_api_token"), undefined);
  assert.equal(tree.props["data-ready"], true);
  app.unmount();
});

test("settings never adds a Cursor section or team request when Cursor is absent", async () => {
  const app = mount("plugin-settings");
  const tree = await loadSettings(app, snapshot);
  assert.equal(nodes(tree, n => n.props["data-provider-settings"] === "cursor").length, 0);
  assert.equal(settingsInput(tree, "cursor_cookie_header"), undefined);
  assert.equal(app.requests.some(r => r.url === "webhooks/cursor-teams"), false);
  assert.equal(nodes(tree, n => typeof n.type === "function" && n.type.name === "CursorTeamSettings").length, 0);
  app.unmount();
});

test("configuration save merges edited fields into latest settings and preserves masked secrets", async () => {
  const app = mount("plugin-settings");
  let tree = await loadSettings(app, { ...snapshot, detected_providers: [{ provider: "cursor", via: "app" }] }, {
    cursor_cookie_header: "********", cursor_agent_keychain: "off", augment_api_token: "********", codexbar_poll_minutes: 5, display_status_bar_mode: "off",
  });
  assert.equal(settingsInput(tree, "cursor_cookie_header").props.value, "");
  assert.equal(settingsInput(tree, "cursor_cookie_header").props.placeholder, "Saved securely");
  settingsInput(tree, "cursor_agent_keychain").props.onChange({ target: { value: "on" } });
  settingsInput(tree, "codexbar_poll_minutes").props.onChange({ target: { value: "8" } });
  assert.equal(settingsInput(tree, "display_tab_percentage").props.value, "auto");
  settingsInput(tree, "display_tab_percentage").props.onChange({ target: { value: "on" } });
  saveSettings(app.render()).props.onClick();
  saveSettings(tree).props.onClick();
  assert.equal(app.requests.at(-1).url, "config");
  const count = app.requests.length;
  app.requests.at(-1).resolve({ config: {
    cursor_cookie_header: "********", cursor_agent_keychain: "off", augment_api_token: "********", codexbar_poll_minutes: 5, display_status_bar_mode: "both", unrelated: "keep",
  } }); await flush();
  assert.equal(app.requests.length, count + 1);
  const request = app.requests.at(-1);
  assert.equal(request.url, "/api/plugins/kandev-provider-usage");
  assert.equal(request.init.method, "PATCH");
  assert.equal(request.init.credentials, "include");
  assert.deepEqual(JSON.parse(request.init.body).config, {
    cursor_cookie_header: "********", cursor_agent_keychain: "on", augment_api_token: "********", codexbar_poll_minutes: 8, display_status_bar_mode: "both", display_tab_percentage: "on", unrelated: "keep",
  });
  request.resolve({ updated: true }); await flush();
  tree = app.render();
  assert.equal(saveSettings(tree).props.disabled, true);
  assert.equal(settingsInput(tree, "display_status_bar_mode").props.value, "both");
  assert.equal(settingsInput(tree, "display_tab_percentage").props.value, "on");
  assert.match(text(tree), /Settings saved/);
  app.unmount();
});

const statusProvider = (tree, id) => nodes(settingsInput(tree, "display_pill_providers"), n => n.type === "input" && n.props.value === id)[0];

test("status provider checkboxes create and persist a subset without losing other settings", async () => {
  const app = mount("plugin-settings");
  const config = { display_status_bar_mode: "both", display_pill_providers: "all", cursor_cookie_header: "********" };
  let tree = await loadSettings(app, snapshot, config);
  assert.equal(statusProvider(tree, "all").props.checked, true);
  statusProvider(tree, "claude").props.onChange({ target: { checked: true } });
  statusProvider(app.render(), "codex").props.onChange({ target: { checked: true } });
  tree = app.render();
  assert.equal(statusProvider(tree, "all").props.checked, false);
  assert.equal(statusProvider(tree, "claude").props.checked, true);
  assert.equal(statusProvider(tree, "codex").props.checked, true);
  saveSettings(tree).props.onClick();
  app.requests.at(-1).resolve({ config: { ...config, augment_api_token: "********" } }); await flush();
  const saved = JSON.parse(app.requests.at(-1).init.body).config;
  assert.equal(saved.display_pill_providers, "claude,codex");
  assert.equal(saved.cursor_cookie_header, "********");
  assert.equal(saved.augment_api_token, "********");
  app.requests.at(-1).resolve({ updated: true }); await flush();
  statusProvider(app.render(), "claude").props.onChange({ target: { checked: false } });
  nodes(app.render(), n => n.type === "button" && text(n) === "Discard changes")[0].props.onClick();
  assert.equal(statusProvider(app.render(), "claude").props.checked, true);
  app.unmount();
  const reopened = mount("plugin-settings");
  tree = await loadSettings(reopened, snapshot, saved);
  assert.equal(statusProvider(tree, "claude").props.checked, true);
  assert.equal(statusProvider(tree, "codex").props.checked, true);
  reopened.unmount();
});

test("status provider choices retain undetected saved providers and support current and all", async () => {
  const app = mount("plugin-settings");
  const config = { display_status_bar_mode: "both", display_pill_providers: "amp,current,codex" };
  let tree = await loadSettings(app, snapshot, config);
  assert.equal(statusProvider(tree, "amp").props.checked, true);
  assert.equal(statusProvider(tree, "current").props.checked, true);
  statusProvider(tree, "claude").props.onChange({ target: { checked: true } });
  saveSettings(app.render()).props.onClick();
  app.requests.at(-1).resolve({ config }); await flush();
  assert.equal(JSON.parse(app.requests.at(-1).init.body).config.display_pill_providers, "amp,current,codex,claude");
  app.requests.at(-1).resolve({ updated: true }); await flush();
  statusProvider(app.render(), "all").props.onChange({ target: { checked: true } });
  tree = app.render();
  assert.equal(statusProvider(tree, "all").props.checked, true);
  assert.equal(statusProvider(tree, "codex").props.checked, false);
  statusProvider(tree, "all").props.onChange({ target: { checked: false } });
  tree = app.render();
  assert.equal(statusProvider(tree, "current").props.checked, true);
  saveSettings(tree).props.onClick();
  app.requests.at(-1).resolve({ config }); await flush();
  assert.equal(JSON.parse(app.requests.at(-1).init.body).config.display_pill_providers, undefined, "empty selection follows the saved provider");
  app.unmount();
});

test("settings show Cursor warnings once while retaining other provider warnings", async () => {
  const app = mount("plugin-settings");
  const tree = await loadSettings(app, { providers: [
    { provider: "cursor", windows: [], detail_warning: "Only selected-team usage is shown." },
    { provider: "codex", windows: [], detail_warning: "Additional quota unavailable." },
  ] });
  for (const message of ["Only selected-team usage is shown.", "Additional quota unavailable."]) {
    assert.equal(nodes(tree, n => n.type === "p" && text(n) === message).length, 1);
  }
  app.unmount();
});

test("settings marks retained usage as a failed refresh", async () => {
  const app = mount("plugin-settings");
  const tree = await loadSettings(app, {
    detected_providers: [{ provider: "claude", via: "cli" }],
    providers: [{ provider: "claude", plan: "max", windows: [] }],
    unavailable: [{ provider: "claude", message: "expired sign-in" }],
  });
  const section = nodes(tree, n => n.props["data-provider-settings"] === "claude")[0];
  assert.match(text(section), /Refresh failed/);
  assert.doesNotMatch(text(section), /Connected/);
  app.unmount();
});

test("settings reports save failures without losing drafts, and permits discarding them", async () => {
  const app = mount("plugin-settings");
  let tree = await loadSettings(app, snapshot);
  settingsInput(tree, "codexbar_poll_minutes").props.onChange({ target: { value: "9" } });
  saveSettings(app.render()).props.onClick();
  app.requests.at(-1).resolve({ config: {} }); await flush();
  app.requests.at(-1).resolve({ error: "Storage unavailable" }, false); await flush();
  tree = app.render();
  assert.match(text(tree), /Storage unavailable/);
  assert.equal(settingsInput(tree, "codexbar_poll_minutes").props.value, "9");
  assert.equal(saveSettings(tree).props.disabled, false);
  nodes(tree, n => n.type === "button" && text(n) === "Discard changes")[0].props.onClick();
  assert.equal(settingsInput(app.render(), "codexbar_poll_minutes").props.value, "5");
  app.unmount();
});

test("saved secrets can be replaced or cleared explicitly and are masked after saving", async () => {
  const app = mount("plugin-settings");
  let tree = await loadSettings(app, { ...snapshot, detected_providers: [{ provider: "cursor", via: "app" }] }, { cursor_cookie_header: "********" });
  settingsInput(tree, "cursor_cookie_header").props.onChange({ target: { value: "new-fixture-cookie" } });
  saveSettings(app.render()).props.onClick();
  app.requests.at(-1).resolve({ config: { cursor_cookie_header: "********", augment_api_token: "********" } }); await flush();
  assert.equal(JSON.parse(app.requests.at(-1).init.body).config.cursor_cookie_header, "new-fixture-cookie");
  app.requests.at(-1).resolve({ updated: true }); await flush();
  tree = app.render();
  assert.equal(settingsInput(tree, "cursor_cookie_header").props.value, "");
  assert.equal(settingsInput(tree, "cursor_cookie_header").props.placeholder, "Saved securely");
  nodes(tree, n => n.type === "button" && text(n) === "Clear saved session cookie")[0].props.onClick();
  saveSettings(app.render()).props.onClick();
  app.requests.at(-1).resolve({ config: { cursor_cookie_header: "********", augment_api_token: "********" } }); await flush();
  const config = JSON.parse(app.requests.at(-1).init.body).config;
  assert.equal(config.cursor_cookie_header, undefined);
  assert.equal(config.augment_api_token, "********");
  app.unmount();
});

test("Providers shown filters providers together with each section's Show usage switch", async () => {
  const app = mount("plugin-settings");
  const config = { disabled_providers: "cursor", codexbar_providers: "claude,cursor", unrelated: "keep" };
  const report = { ...snapshot, detected_providers: ["claude", "codex", "cursor"].map(provider => ({ provider, via: "cli" })) };
  let tree = await loadSettings(app, report, config);
  const picker = () => settingsInput(tree, "shown_providers");
  const summary = () => text(nodes(picker(), n => n.type === "summary"));
  const box = id => nodes(picker(), n => n.props.value === id)[0];
  const toggle = (id, checked) => { box(id).props.onChange({ target: { checked } }); tree = app.render(); };
  assert.equal(summary(), "Claude");
  assert.deepEqual(["claude", "codex", "cursor"].map(id => box(id).props.checked), [true, false, false]);

  toggle("claude", false);
  assert.equal(summary(), "None", "clearing every provider is a valid choice");
  const section = nodes(tree, n => n.props["data-provider-settings"] === "claude")[0];
  assert.equal(nodes(section, n => n.props.type === "checkbox")[0].props.checked, false, "the section switch follows");
  toggle("codex", true);
  toggle("cursor", true);
  assert.equal(summary(), "Codex / OpenAI, Cursor");

  saveSettings(tree).props.onClick();
  app.requests.at(-1).resolve({ config }); await flush();
  assert.deepEqual(JSON.parse(app.requests.at(-1).init.body).config,
    { disabled_providers: "claude", codexbar_providers: "claude,cursor,codex", unrelated: "keep" });
  app.unmount();
});

test("omp is switched on and off like any provider, by its own setting", async () => {
  const report = { ...snapshot, detected_providers: ["claude", "omp"].map(provider => ({ provider, via: "cli" })) };
  const section = tree => nodes(tree, n => n.props["data-provider-settings"] === "omp")[0];
  const box = tree => nodes(section(tree), n => n.props.type === "checkbox")[0];
  const pick = (tree, id) => nodes(settingsInput(tree, "shown_providers"), n => n.props.value === id)[0];
  for (const [config, from, saved] of [
    [{ codexbar_providers: "claude" }, false, { codexbar_providers: "claude", omp_usage_enabled: "on" }],
    [{ disabled_providers: "omp", omp_usage_enabled: "on" }, false, { omp_usage_enabled: "on" }],
    [{ codexbar_providers: "claude", omp_usage_enabled: "on" }, true, { codexbar_providers: "claude", omp_usage_enabled: "off" }],
  ]) for (const control of [box, tree => pick(tree, "omp")]) {
    const app = mount("plugin-settings");
    let tree = await loadSettings(app, report, config);
    assert.equal(box(tree).props.checked, from);
    assert.equal(pick(tree, "omp").props.checked, from);
    assert.equal(nodes(section(tree), n => n.props.id === "provider-setting-omp_usage_command").length, 1);
    control(tree).props.onChange({ target: { checked: !from } });
    tree = app.render();
    assert.equal(box(tree).props.checked, !from);
    saveSettings(tree).props.onClick();
    app.requests.at(-1).resolve({ config }); await flush();
    assert.deepEqual(JSON.parse(app.requests.at(-1).init.body).config, saved);
    app.unmount();
  }
});

test("the omp path can be entered before omp is detected", async () => {
  const path = tree => nodes(tree, n => n.props.id === "provider-setting-omp_usage_command");
  for (const detected of [[], ["claude"], ["claude", "omp"]]) {
    const app = mount("plugin-settings");
    let tree = await loadSettings(app, { ...snapshot, providers: [], detected_providers: detected.map(provider => ({ provider, via: "cli" })) }, {});
    assert.equal(path(tree).length, 1, detected.join());
    path(tree)[0].props.onChange({ target: { value: "/opt/omp" } });
    tree = app.render();
    saveSettings(tree).props.onClick();
    app.requests.at(-1).resolve({ config: {} }); await flush();
    assert.deepEqual(JSON.parse(app.requests.at(-1).init.body).config, { omp_usage_command: "/opt/omp" });
    app.unmount();
  }
});

test("the omp section shows its usage or why there is none", async () => {
  const omp = { provider: "omp", source: "omp", accounts: ["Claude · a@example.com"], windows: [{ account: 1, label: "Claude weekly", account_label: "weekly", utilization_pct: 41 }] };
  const failure = { provider: "omp", message: "exit status 1" };
  for (const [data, expected] of [
    [{ providers: [omp] }, /Connected.*41% used.*Claude · a@example\.com.*omp CLI/s],
    [{ providers: [], unavailable: [failure] }, /Unavailable.*Run omp usage.*exit status 1/s],
    [{ providers: [omp], unavailable: [failure] }, /Refresh failed.*41% used/s],
  ]) {
    const app = mount("plugin-settings");
    const tree = await loadSettings(app, { ...snapshot, detected_providers: [{ provider: "omp", via: "cli" }], ...data }, { omp_usage_enabled: "on" });
    assert.match(text(nodes(tree, n => n.props["data-provider-settings"] === "omp")[0]), expected);
    app.unmount();
  }
});

test("settings edits survive rescanning and do not accept invalid numeric values", async () => {
  const app = mount("plugin-settings");
  let tree = await loadSettings(app, snapshot);
  settingsInput(tree, "codexbar_poll_minutes").props.onChange({ target: { value: "0" } });
  nodes(app.render(), n => n.type === "button" && text(n) === "Rescan providers")[0].props.onClick();
  app.requests.at(-1).resolve(snapshot); await flush();
  tree = app.render();
  assert.equal(settingsInput(tree, "codexbar_poll_minutes").props.value, "0");
  const count = app.requests.length;
  saveSettings(tree).props.onClick();
  assert.equal(app.requests.length, count);
  assert.match(text(app.render()), /Enter a valid value/);
  app.unmount();
});

test("provider switches preserve other exclusions and expand an existing poll allowlist", async () => {
  const app = mount("plugin-settings");
  const tree = await loadSettings(app, { ...snapshot, detected_providers: [{ provider: "cursor", via: "app" }] }, { codexbar_providers: "claude", disabled_providers: "cursor,grok" });
  const cursorSection = nodes(tree, n => n.props["data-provider-settings"] === "cursor")[0];
  const enabled = nodes(cursorSection, n => n.type === "input" && n.props.type === "checkbox")[0];
  assert.equal(enabled.props.checked, false);
  enabled.props.onChange({ target: { checked: true } });
  saveSettings(app.render()).props.onClick();
  app.requests.at(-1).resolve({ config: { codexbar_providers: "claude", disabled_providers: "cursor,grok,amp" } }); await flush();
  const config = JSON.parse(app.requests.at(-1).init.body).config;
  assert.equal(config.disabled_providers, "grok,amp");
  assert.equal(config.codexbar_providers, "claude,cursor");
  app.unmount();
});

test("extra providers are saved from Advanced and keep the meaning of the provider list", async () => {
  const report = { ...snapshot, providers: [], detected_providers: ["claude", "deepseek", "openrouter"].map(provider => ({ provider, via: "cli" })) };
  const extra = "codexbar_extra_providers";
  for (const { config, edits, shown, saved } of [
    { config: { unrelated: "keep" }, edits: { [extra]: "deepseek, openrouter" }, shown: "claude,deepseek,openrouter",
      saved: { unrelated: "keep", [extra]: "deepseek, openrouter" } },
    { config: { [extra]: "deepseek" }, edits: { [extra]: "" }, shown: "claude,deepseek,openrouter", saved: {} },
    { config: { codexbar_providers: "claude", [extra]: " DeepSeek ,deepseek" }, edits: { deepseek: false }, shown: "claude,deepseek",
      saved: { codexbar_providers: "claude", [extra]: " DeepSeek ,deepseek", disabled_providers: "deepseek" } },
    { config: { codexbar_providers: "claude", [extra]: "deepseek", disabled_providers: "deepseek" }, edits: { deepseek: true }, shown: "claude",
      saved: { codexbar_providers: "claude", [extra]: "deepseek" } },
    { config: { codexbar_providers: "claude", [extra]: "deepseek" }, edits: { openrouter: true }, shown: "claude,deepseek",
      saved: { codexbar_providers: "claude,openrouter", [extra]: "deepseek" } },
    { config: { codexbar_providers: "claude", [extra]: "all" }, edits: { claude: false }, shown: "claude,deepseek,openrouter",
      saved: { codexbar_providers: "claude", [extra]: "all", disabled_providers: "claude" } },
    // The switch is edited first, but the new list decides whether it adds the provider.
    { config: { codexbar_providers: "claude", disabled_providers: "deepseek" }, edits: { deepseek: true, [extra]: "deepseek" }, shown: "claude",
      saved: { codexbar_providers: "claude", [extra]: "deepseek" } },
  ]) {
    const app = mount("plugin-settings");
    const tree = await loadSettings(app, report, config);
    const boxes = nodes(settingsInput(tree, "shown_providers"), n => n.type === "input");
    assert.equal(boxes.filter(box => box.props.checked).map(box => box.props.value).join(), shown);
    for (const [key, value] of Object.entries(edits)) {
      if (key === extra) settingsInput(tree, key).props.onChange({ target: { value } });
      else boxes.find(box => box.props.value === key).props.onChange({ target: { checked: value } });
    }
    saveSettings(app.render()).props.onClick();
    app.requests.at(-1).resolve({ config }); await flush();
    assert.deepEqual(JSON.parse(app.requests.at(-1).init.body).config, saved);
    app.unmount();
  }
});

test("settings leaves the schema fallback available when the custom editor cannot load", async () => {
  const app = mount("plugin-settings"); app.render();
  app.requests.find(r => r.url === "config").reject(new Error("No connection"));
  app.requests.find(r => r.url === "webhooks/providers").resolve(snapshot); await flush();
  const tree = app.render();
  assert.equal(tree.props["data-ready"], false);
  assert.equal(saveSettings(tree), undefined);
  assert.match(text(tree), /Use the settings form below/);
  app.unmount();
});

test("settings stops a pending read before issuing PATCH if the editor unmounts", async () => {
  const app = mount("plugin-settings");
  const tree = await loadSettings(app, snapshot);
  settingsInput(tree, "codexbar_poll_minutes").props.onChange({ target: { value: "7" } });
  saveSettings(app.render()).props.onClick();
  app.unmount();
  const writes = app.writes, requests = app.requests.length;
  app.requests.at(-1).resolve({ config: {} }); await flush();
  assert.equal(app.writes, writes);
  assert.equal(app.requests.length, requests);
});

test("registers shared, Dockview, status and settings surfaces", () => {
  assert.deepEqual([...mount().registrations.keys()].sort(), ["app-status-bar-right", "chat-top-bar", "main-top-bar", "plugin-settings"]);
});

for (const slotProps of [undefined, { workspaceId: "workspace", currentPage: "kanban", presentation: "desktop" }, { currentPage: "tasks", presentation: "mobile" }]) {
  test(`unscoped toolbar selects saved provider and refreshes (${JSON.stringify(slotProps)})`, async () => {
    const app = mount("main-top-bar", slotProps, "codex");
    app.render();
    assert.equal(app.requests[0].url, "webhooks/providers");
    app.requests[0].resolve(snapshot); await flush();
    assert.equal(trigger(app.render()).props.text, "61%");
    trigger(app.render()).props.onClick();
    const opened = app.render();
    assert.match(text(opened), /61% used/);
    nodes(opened, n => n.type === "button" && text(n) === "Refresh")[0].props.onClick();
    assert.equal(app.requests.at(-1).url, "webhooks/providers?refresh=1");
    app.requests.at(-1).resolve(snapshot); await flush();
    const tabs = nodes(app.render(), n => n.type === "button" && n.props.title?.includes("Claude"));
    tabs[0].props.onClick();
    assert.equal(app.saved, "claude");
    assert.equal(trigger(app.render()).props.text, "17%");
    app.unmount();
    assert.equal(app.intervals.size, 0);
  });
}

test("provider tabs default to names and show used quota when percentages are enabled", async () => {
  for (const enabled of [false, true]) {
    const app = mount();
    app.render();
    app.requests[0].resolve({ ...snapshot, ...(enabled ? { tab_percentage: true } : {}), providers: [
      { provider: "antigravity", windows: [], antigravity_quota_groups: [
        { label: "Gemini", limits: [{ label: "Weekly", utilization_pct: 53.03 }] },
      ] },
      { provider: "codex", windows: [] },
    ] });
    await flush();
    trigger(app.render()).props.onClick();
    const tabs = nodes(app.render(), n => n.type === "button" && n.props["aria-pressed"] !== undefined);
    assert.equal(tabs.length, 2);
    assert.equal(text(tabs[0]), enabled ? "53%" : "Antigravity");
    assert.equal(text(tabs[1]), enabled ? "—" : "Codex");
    assert.equal(tabs[0].props["aria-label"], enabled ? "Antigravity · 53% used" : "Antigravity");
    assert.equal(tabs[1].props["aria-label"], enabled ? "Codex / OpenAI · Usage unavailable" : "Codex / OpenAI");
    app.unmount();
  }
});

test("provider tabs drag and keyboard-reorder providers and remember the order", async () => {
  const report = {
    providers: [
      { provider: "claude", windows: [{ utilization_pct: 17 }] },
      { provider: "codex", windows: [{ utilization_pct: 61 }] },
      { provider: "grok", windows: [{ utilization_pct: 5 }] },
    ],
  };
  const app = mount("main-top-bar", { presentation: "desktop" }, "claude");
  app.render();
  app.requests[0].resolve(report); await flush();
  trigger(app.render()).props.onClick();
  const tabs = (tree) => nodes(tree, (n) => n.type === "button" && n.props["data-provider"]).map((n) => n.props["data-provider"]);
  let tree = app.render();
  assert.deepEqual(tabs(tree), ["claude", "codex", "grok"]);

  const buttons = nodes(tree, (n) => n.type === "button" && n.props["data-provider"]);
  const node = { setAttribute() {}, removeAttribute() {} };
  const transfer = {
    effectAllowed: "", dropEffect: "", value: "",
    setData(_type, value) { this.value = value; },
    getData() { return this.value; },
  };
  buttons[2].props.onDragStart({ currentTarget: node, dataTransfer: transfer });
  buttons[0].props.onDragOver({ currentTarget: node, dataTransfer: transfer, preventDefault() {} });
  buttons[0].props.onDrop({ currentTarget: node, dataTransfer: transfer, preventDefault() {} });
  tree = app.render();
  assert.deepEqual(tabs(tree), ["grok", "claude", "codex"]);
  assert.deepEqual(JSON.parse(app.saved), ["grok", "claude", "codex"]);
  assert.equal(nodes(tree, (n) => n.props["data-provider"] === "claude")[0].props["aria-pressed"], true,
    "reordering does not change the selected provider");

  const reordered = nodes(tree, (n) => n.type === "button" && n.props["data-provider"]);
  reordered[0].props.onKeyDown({ altKey: true, key: "ArrowRight", preventDefault() {}, stopPropagation() {} });
  tree = app.render();
  assert.deepEqual(tabs(tree), ["claude", "grok", "codex"]);
  assert.deepEqual(JSON.parse(app.saved), ["claude", "grok", "codex"]);
  app.unmount();

  const reopened = mount("main-top-bar", { presentation: "desktop" }, JSON.stringify(["grok", "codex"]));
  reopened.render();
  reopened.requests[0].resolve(report); await flush();
  assert.equal(trigger(reopened.render()).props.text, "5.0%", "the first saved provider is the default selection");
  trigger(reopened.render()).props.onClick();
  assert.deepEqual(tabs(reopened.render()), ["grok", "codex", "claude"]);
  reopened.unmount();
});

test("the topbar and tabs show Antigravity's last reported usage or just its icon", async () => {
  const now = Date.parse("2026-12-03T07:00:00Z");
  const app = mount("main-top-bar", { presentation: "mobile" }, "antigravity", { now });
  const partner = { label: "Claude + GPT", limits: [{ label: "Reported limit", utilization_pct: 0 }] };
  const unknownGemini = { label: "Gemini", limits: [
    { label: "Weekly", utilization_pct: 0, usage_unknown: true, reset_description: "resets in 2d 3h" },
  ] };
  const report = (groups, lastReported) => ({ tab_percentage: true, providers: [
    { provider: "antigravity", windows: [], antigravity_quota_groups: groups, antigravity_last_reported: lastReported },
    snapshot.providers[1],
  ] });

  app.render();
  app.requests[0].resolve(report([partner]));
  await flush();
  const action = trigger(app.render());
  assert.equal(action.props.text, undefined);
  assert.equal(action.props.icon.props.viewBox, "0 0 100 100");
  assert.equal(action.props.label, "Provider usage · Gemini quota unavailable");

  action.props.onClick();
  const opened = app.render();
  const tab = nodes(opened, n => n.type === "button" && n.props["aria-pressed"] === true)[0];
  assert.equal(text(tab), "");
  assert.equal(nodes(tab, n => n.type === "svg").length, 1);
  assert.equal(tab.props["aria-label"], "Antigravity · Gemini quota unavailable");
  assert.ok(nodes(opened, n => n.type === "p" && text(n) === "Gemini quota unavailable").length);
  const meters = nodes(opened, n => n.props.role === "meter");
  assert.equal(meters.length, 1);
  assert.equal(meters[0].props["aria-label"], "Claude + GPT Reported limit usage");
  assert.equal(meters[0].props["aria-valuetext"], "0% used");

  const refresh = tree => nodes(tree, n => n.type === "button" && text(n) === "Refresh")[0].props.onClick();
  refresh(opened);
  app.requests.at(-1).resolve(report([unknownGemini, partner]));
  await flush();
  const resetOnly = app.render();
  assert.equal(trigger(resetOnly).props.text, undefined);
  assert.ok(nodes(resetOnly, n => n.type === "p" && text(n) === "Gemini quota unavailable").length);
  const gemini = nodes(resetOnly, n => n.props["data-antigravity-quota-group"] === "Gemini")[0];
  assert.match(text(gemini), /Not reported/);
  assert.match(text(gemini), /resets in 2d 3h/);
  assert.equal(nodes(gemini, n => n.props.role === "meter").length, 0);

  refresh(resetOnly);
  const last = { utilization_pct: 92.4, reset_at: "2026-12-03T08:00:00Z" };
  app.requests.at(-1).resolve(report([unknownGemini, partner], last));
  await flush();
  const retained = app.render();
  const description = "Gemini quota unavailable · Last reported usage 92%";
  assert.equal(trigger(retained).props.text, "92%");
  assert.equal(trigger(retained).props.label, "Provider usage · " + description);
  assert.equal(trigger(retained).props.tone, undefined);
  const retainedTab = nodes(retained, n => n.type === "button" && n.props["aria-pressed"] === true)[0];
  assert.equal(text(retainedTab), "92%");
  assert.equal(retainedTab.props["aria-label"], "Antigravity · " + description);
  assert.ok(nodes(retained, n => n.type === "p" && text(n) === description).length);
  assert.equal(nodes(retained, n => n.props.role === "meter").length, 1);

  app.advanceTo(Date.parse(last.reset_at));
  const expired = app.render();
  assert.equal(trigger(expired).props.text, undefined);
  const expiredTab = nodes(expired, n => n.type === "button" && n.props["aria-pressed"] === true)[0];
  assert.equal(text(expiredTab), "");
  assert.doesNotMatch(text(expired), /Last reported usage/);

  refresh(expired);
  app.requests.at(-1).resolve(report([
    unknownGemini,
    { label: "Gemini 4 Argon", limits: [{ label: "Weekly", utilization_pct: 0 }] },
    partner,
  ]));
  await flush();
  const recovered = app.render();
  assert.equal(trigger(recovered).props.text, "0%");
  assert.doesNotMatch(text(recovered), /Gemini quota unavailable/);
  app.unmount();
});

test("both topbar slots use one host Action and retain the disclosure trigger", async () => {
  for (const [slot, slotProps] of [
    ["main-top-bar", { currentPage: "kanban", presentation: "desktop" }],
    ["chat-top-bar", { taskId: "task/1", activeSessionId: "session/1", presentation: "desktop" }],
  ]) {
    const app = mount(slot, slotProps, "codex");
    let tree = app.render();
    let action = trigger(tree);
    assert.equal(action.type, app.Action);
    assert.equal(action.props.label, "Provider usage");
    assert.equal(action.props.tooltip, "", "the rich disclosure replaces the host's default label tooltip");
    assert.equal(action.props.text, undefined, "loading keeps the action icon-only");
    assert.equal(action.props["aria-expanded"], false);
    assert.equal(typeof action.props.onClick, "function");
    assert.equal(typeof action.props.onFocus, "function");
    assert.equal(action.props.icon.props["aria-hidden"], "true", "the host supplies the accessible action name");
    for (const prop of ["className", "style", "size", "variant", "asChild"]) {
      assert.equal(Object.hasOwn(action.props, prop), false, `${prop} is host-owned`);
    }
    assert.equal(nodes(tree, n => n.props.id === "provider-usage-topbar").length, 1);

    app.requests[0].resolve({ ...snapshot, status_bar_mode: "off" }); await flush();
    tree = app.render();
    action = trigger(tree);
    assert.equal(action.props.text, "61%", "topbar usage is visible with the global status bar off");
    assert.equal(action.props.label, "Provider usage · 61%");

    action.props.onFocus();
    tree = app.render();
    assert.equal(trigger(tree).props["aria-expanded"], true);
    assert.match(text(tree), /61%/);
    assert.equal(nodes(tree, n => n.props["data-provider-usage-panel"] === "true").length, 1);
    trigger(tree).props.onClick();
    assert.equal(trigger(app.render()).props["aria-expanded"], false);
    app.unmount();
  }
});

test("right-clicking either desktop toolbar opens a shortcut to Provider Usage settings", async () => {
  for (const slot of ["main-top-bar", "chat-top-bar"]) {
    const destinations = [];
    const app = mount(slot, { presentation: "desktop" }, "", {
      popoverSupported: true,
      navigate: path => destinations.push(path),
    });
    const popover = tree => nodes(tree, n => n.type === "popover")[0];
    let tree = app.render();
    trigger(tree).props.onFocus();
    tree = app.render();
    const [anchor] = nodes(tree, n => n.props.onContextMenu);
    let prevented = false;
    anchor.props.onContextMenu({ preventDefault() { prevented = true; } });
    tree = app.render();
    assert.ok(prevented, "the native context menu is suppressed");
    assert.equal(popover(tree).props.open, true);
    assert.equal(nodes(tree, n => n.props["data-provider-usage-panel"]).length, 0);

    const [link] = nodes(popover(tree), n => n.type === "a" && text(n) === "Plugin settings");
    assert.equal(link.props.href, "/settings/plugins/kandev-provider-usage");
    link.props.onClick({ preventDefault() {} });
    assert.deepEqual(destinations, [link.props.href]);
    assert.equal(popover(app.render()).props.open, false);
    app.unmount();
  }
});

test("topbar Action stays an icon while loading, with no providers, and after an error", async () => {
  const app = mount("main-top-bar", { presentation: "mobile" });
  let tree = app.render();
  let action = trigger(tree);
  assert.equal(action.type, app.Action);
  assert.equal(action.props.text, undefined);
  assert.equal(action.props.onFocus, undefined, "phone activation remains tap-driven");
  app.requests[0].resolve({ providers: [] }); await flush();
  tree = app.render();
  action = trigger(tree);
  assert.equal(action.props.text, undefined);
  action.props.onClick();
  tree = app.render();
  assert.equal(trigger(tree).props["aria-expanded"], true);
  assert.match(text(tree), /No provider usage yet/);
  app.unmount();

  const failed = mount("chat-top-bar", { taskId: "task/2", activeSessionId: "session/2" });
  failed.render();
  failed.requests[0].reject(new Error("offline")); await flush();
  action = trigger(failed.render());
  assert.equal(action.type, failed.Action);
  assert.equal(action.props.text, undefined);
  assert.equal(action.props.label, "Provider usage");
  failed.unmount();
});

test("topbar only shows a percentage for active, reported quota", async () => {
  const app = mount("main-top-bar", { presentation: "desktop" }, "codex", { now: Date.UTC(2026, 10, 30) });
  const unavailable = [
    { label: "weekly", utilization_pct: 100, reset_at: "2026-11-29T00:00:00Z" },
    { label: "unknown", utilization_pct: 100, usage_unknown: true },
    { label: "missing" },
  ];
  app.render();
  app.requests[0].resolve({ providers: [{ provider: "codex", windows: unavailable }] }); await flush();
  assert.equal(trigger(app.render()).props.text, undefined);

  [...app.intervals.values()][0]();
  app.requests[1].resolve({ providers: [{ provider: "codex", windows: [
    ...unavailable, { label: "weekly", utilization_pct: 0, reset_at: "2026-12-06T00:00:00Z" },
  ] }] }); await flush();
  assert.equal(trigger(app.render()).props.text, "0%");
  app.unmount();
});

test("provider usage English and pt-PT labels are registered and looked up by i18n", () => {
  const localized = mount("main-top-bar", { presentation: "desktop" }, "", {
    i18nLocale: "pt-pt",
  });
  assert.equal(localized.translationCatalogs.en.providerUsage, "Provider usage");
  assert.equal(localized.translationCatalogs["pt-pt"].providerUsage, "Utilização do fornecedor");
  assert.equal(localized.translationCatalogs.en.cursorDailyUsage, "Daily Usage");
  assert.equal(localized.translationCatalogs["pt-pt"].cursorDailyUsage, "Utilização diária");
  assert.equal(localized.translationCatalogs["pt-pt"].cursorDailyTodayUtc, "Hoje · UTC");
  const action = trigger(localized.render());
  assert.equal(action.props.label, "Utilização do fornecedor");
  assert.equal(action.props.tooltip, "");
  assert.equal(localized.translationCalls.length, 1);
  assert.equal(localized.translationCalls[0].key, "providerUsage");
  assert.equal(localized.translationCalls[0].defaultValue, "Provider usage");
  localized.unmount();

  const english = mount("main-top-bar", { presentation: "desktop" }, "", { i18nLocale: "en" });
  assert.equal(trigger(english.render()).props.label, "Provider usage");
  english.unmount();

  const withoutI18n = mount("main-top-bar", { presentation: "desktop" });
  assert.equal(trigger(withoutI18n.render()).props.label, "Provider usage");
  assert.equal(withoutI18n.translationCalls.length, 0);
  withoutI18n.unmount();
});

test("older registries without translation support keep the English label fallback", () => {
  const app = mount("main-top-bar", { presentation: "desktop" }, "", {
    actionsSupported: false,
    i18nLocale: "pt-pt",
    translationRegistrationSupported: false,
  });
  const triggerNode = trigger(app.render());
  assert.equal(triggerNode.props["aria-label"], "Provider usage");
  assert.equal(app.translationCatalogs.en, undefined);
  assert.equal(app.translationCalls[0].key, "providerUsage");
  app.unmount();
});

test("topbar Action shows just the percentage at the warning threshold", async () => {
  const app = mount("main-top-bar", { presentation: "desktop" }, "antigravity");
  app.render();
  app.requests[0].resolve({ providers: [
    { provider: "codex", windows: [{ utilization_pct: 100 }] },
    { provider: "antigravity", windows: [{ label: "Raw model entry", utilization_pct: 100 }],
      antigravity_quota_groups: [{ label: "Gemini", limits: [
        { label: "Weekly", utilization_pct: 91 },
        { label: "5-hour", utilization_pct: 100, reset_at: "2020-01-01T00:00:00Z" },
      ] }, { label: "Claude + GPT", limits: [
        { label: "Weekly", utilization_pct: 100, usage_unknown: true },
      ] }] },
  ] }); await flush();
  const action = trigger(app.render());
  assert.equal(action.type, app.Action);
  assert.equal(action.props.text, "91%");
  assert.equal(action.props.label, "Provider usage · 91% · Gemini weekly limit nearly reached");
  assert.equal(action.props.tone, "warning");
  assert.equal(Object.hasOwn(action.props, "style"), false);
  assert.equal(Object.hasOwn(action.props, "className"), false);
  app.unmount();
});

test("an older host renders one Button and opens the same subscription details", async () => {
  const app = mount("main-top-bar", { presentation: "desktop" }, "codex", {
    actionsSupported: false,
    i18nLocale: "pt-pt",
  });
  app.render();
  app.requests[0].resolve({ ...snapshot, current_provider: "codex" }); await flush();
  const tree = app.render();
  const fallback = trigger(tree);
  assert.equal(fallback.type, "button");
  assert.equal(fallback.props["data-provider-usage-legacy"], "true");
  assert.equal(fallback.props["aria-label"], "Utilização do fornecedor · 61%");
  assert.equal(fallback.props["data-provider-usage-mode"], "pill");
  assert.equal(text(fallback), "61%");
  fallback.props.onClick();
  assert.match(text(app.render()), /61% used/);
  assert.equal(nodes(tree, n => n.props.id === "provider-usage-topbar").length, 1);
  assert.equal(nodes(tree, n => n.props["data-provider-usage-legacy"] === "true").length, 1);
  app.unmount();

  const withoutI18n = mount("main-top-bar", { presentation: "desktop" }, "", { actionsSupported: false });
  assert.equal(trigger(withoutI18n.render()).props["aria-label"], "Provider usage");
  withoutI18n.unmount();
});

test("unscoped fallback, empty, error and silent poll recovery", async () => {
  const app = mount("main-top-bar", {}, "missing");
  app.render(); app.requests[0].resolve(snapshot); await flush();
  trigger(app.render()).props.onClick(); app.render();
  assert.match(text(app.render()), /17% used/);
  [...app.intervals.values()][0](); app.requests.at(-1).reject(new Error("offline")); await flush();
  assert.match(text(app.render()), /17%/);
  nodes(app.render(), n => n.type === "button" && text(n) === "Refresh")[0].props.onClick();
  const busy = nodes(app.render(), n => n.type === "button" && text(n) === "Refreshing…")[0];
  assert.equal(busy.props.disabled, true);
  assert.equal(busy.props["aria-busy"], true);
  assert.match(text(app.render()), /Refreshing usage/);
  app.requests.at(-1).reject(new Error("offline")); await flush();
  assert.match(text(app.render()), /Showing earlier usage: offline/);
  assert.match(text(app.render()), /17% used/);
  [...app.intervals.values()][0](); app.requests.at(-1).resolve({ providers: [] }); await flush();
  assert.match(text(app.render()), /No provider usage yet/);
  app.unmount();
});

test("Dockview opens the saved subscription using account-wide requests", async () => {
  const app = mount("chat-top-bar", { taskId: "task/1", activeSessionId: "session/1" }, "claude");
  app.render();
  assert.equal(app.requests[0].url, "webhooks/providers");
  app.requests[0].resolve({ ...snapshot, current_provider: "codex" }); await flush();
  trigger(app.render()).props.onClick();
  assert.match(text(app.render()), /17% used/);
  assert.doesNotMatch(text(app.render()), /this session/);
  app.unmount();
});

test("mobile menu expands in flow and opens on tap without focus toggling it closed", () => {
  const app = mount("main-top-bar", { presentation: "mobile" });
  let tree = app.render();
  trigger(tree).props.onFocus?.(); tree = app.render();
  trigger(tree).props.onClick(); tree = app.render();
  assert.equal(trigger(tree).props["aria-expanded"], true);
  assert.equal(nodes(tree, n => n.props.style?.position === "fixed").length, 0);
  assert.equal(nodes(tree, n => n.type === "article").length, 1);
  tree.props.onMouseLeave?.();
  assert.equal(app.timeouts.size, 0, "touch panel does not depend on hover timers");
  app.unmount();
});

test("navigation clears hover timeout and ignores an in-flight response", async () => {
  const app = mount();
  const tree = app.render();
  tree.props.onMouseLeave();
  app.unmount();
  assert.equal(app.intervals.size, 0);
  assert.equal(app.timeouts.size, 0);
  const writes = app.writes;
  app.requests[0].resolve(snapshot); await flush();
  assert.equal(app.writes, writes, "unmounted toolbar must not update state");
});


test("changing chats keeps the subscription request and poll timer", async () => {
  const app = mount("chat-top-bar", { taskId: "old", activeSessionId: "old-session" });
  app.render();
  const [timer] = app.intervals.keys();
  app.render({ taskId: "new", activeSessionId: "new-session" });
  assert.deepEqual([...app.intervals.keys()], [timer]);
  assert.equal(app.requests.length, 1);
  app.requests[0].resolve({ ...snapshot, current_provider: "codex" }); await flush();
  trigger(app.render()).props.onClick();
  assert.match(text(app.render()), /17% used/);
  app.unmount();
  assert.equal(app.intervals.size, 0);
});

for (const fails of [false, true]) {
  test(`settings update uses POST, keeps status visible and reports ${fails ? "failure" : "success"}`, async () => {
    const app = mount("plugin-settings");
    const data = { ...snapshot, codexbar: { installed: true, version: "0.45.2", source: "download", command: "/old/CodexBarCLI" } };
    app.render(); app.requests[0].resolve(data);
    app.requests.find(r => r.url === "config").resolve({ config: {} }); await flush();
    const update = nodes(app.render(), n => n.type === "button" && text(n) === "Update CodexBar")[0];
    assert.ok(update);
    update.props.onClick();
    assert.equal(app.requests.at(-1).url, "webhooks/update");
    assert.equal(app.requests.at(-1).init.method, "POST");
    assert.match(text(app.render()), /Updating/);
    assert.match(text(app.render()), /0.45.2/);
    assert.ok(nodes(app.render(), n => n.type === "button").every(n => n.props.disabled));
    // A timer poll must not clear the busy state or start another request.
    const count = app.requests.length;
    [...app.intervals.values()][0]();
    assert.equal(app.requests.length, count);
    if (fails) {
      app.requests.at(-1).resolve({ error: "checksum mismatch" }, false); await flush();
      assert.match(text(app.render()), /checksum mismatch/);
      assert.match(text(app.render()), /0.45.2/);
    } else {
      app.requests.at(-1).resolve({ codexbar: { ...data.codexbar, version: "0.60.2", command: "/new/CodexBarCLI" }, message: "CodexBar is up to date (0.60.2)." }); await flush();
      assert.match(text(app.render()), /0.60.2/);
      assert.match(text(app.render()), /up to date/);
    }
    assert.equal(nodes(app.render(), n => n.type === "button" && text(n) === "Update CodexBar")[0].props.disabled, false);
    app.unmount();
  });
}

const teamList = { selected_team_id: "30677937", teams: [
  { id: "30677936", name: "Other team" }, { id: "30677937", name: "Selected team" },
] };
const picker = tree => nodes(tree, n => n.type === "select")[0];
const saveTeam = tree => nodes(tree, n => n.type === "button" && text(n) === "Save team")[0];
const reloadTeams = tree => nodes(tree, n => n.type === "button" && text(n) === "Reload teams")[0];

test("Cursor settings loads team names, preserves the saved choice, and saves only the team ID", async () => {
  let refreshes = 0;
  const app = mount("cursor-team-settings", { onSaved() { refreshes++; } });
  assert.equal(picker(app.render()).props.disabled, true);
  assert.equal(app.requests[0].url, "webhooks/cursor-teams");
  app.requests[0].resolve(teamList); await flush();
  let tree = app.render();
  assert.equal(picker(tree).props.value, "30677937");
  assert.deepEqual(nodes(tree, n => n.type === "option").map(text), ["Account usage (automatic)", "Other team", "Selected team"]);
  assert.equal(saveTeam(tree).props.disabled, true);
  picker(tree).props.onChange({ target: { value: "30677936" } });
  tree = app.render(); saveTeam(tree).props.onClick();
  saveTeam(tree).props.onClick(); // rapid repeat must not send duplicate writes
  assert.equal(app.requests.length, 2);
  assert.equal(app.requests[1].url, "webhooks/cursor-team");
  assert.equal(app.requests[1].init.method, "POST");
  assert.deepEqual(JSON.parse(app.requests[1].init.body), { team_id: "30677936" });
  assert.equal(picker(app.render()).props.disabled, true);
  app.requests[1].resolve({ selected_team_id: "30677936" }); await flush();
  tree = app.render();
  assert.equal(picker(tree).props.value, "30677936");
  assert.equal(saveTeam(tree).props.disabled, true);
  assert.equal(refreshes, 1);
  assert.match(text(tree), /Team saved/);
  app.unmount();
});

test("Cursor settings distinguishes duplicate names and retains an unavailable saved team", async () => {
  const app = mount("cursor-team-settings"); app.render();
  app.requests[0].resolve({ selected_team_id: "99", teams: [{ id: "1", name: "Same" }, { id: "2", name: "Same" }] }); await flush();
  let tree = app.render();
  assert.equal(picker(tree).props.value, "99");
  assert.match(text(tree), /Unavailable team \(99\)/);
  assert.match(text(tree), /Same \(1\)Same \(2\)/);
  assert.equal(saveTeam(tree).props.disabled, true);
  picker(tree).props.onChange({ target: { value: "" } });
  tree = app.render(); saveTeam(tree).props.onClick();
  assert.deepEqual(JSON.parse(app.requests[1].init.body), { team_id: "" });
  app.requests[1].resolve({ selected_team_id: "" }); await flush();
  assert.doesNotMatch(text(app.render()), /Unavailable team/);
  app.unmount();
});

test("Cursor settings handles empty membership, initial auth failure and retry", async () => {
  const app = mount("cursor-team-settings"); app.render();
  app.requests[0].resolve({ error: "Sign in to Cursor." }, false); await flush();
  let tree = app.render();
  assert.match(text(tree), /Sign in to Cursor/);
  assert.equal(picker(tree).props.disabled, true);
  assert.equal(saveTeam(tree).props.disabled, true);
  reloadTeams(tree).props.onClick();
  app.requests[1].resolve({ selected_team_id: "", teams: [] }); await flush();
  tree = app.render();
  assert.match(text(tree), /No teams were found/);
  assert.equal(nodes(tree, n => n.type === "option").length, 1);
  assert.equal(picker(tree).props.value, "");
  app.unmount();
});

test("Cursor settings retains saved scope after team auth failure and explicitly saves account mode", async () => {
  let refreshes = 0;
  const app = mount("cursor-team-settings", { onSaved() { refreshes++; } }); app.render();
  app.requests[0].resolve({ selected_team_id: "99", selection_known: true, teams: [], error: "Cursor desktop Safe Storage access was denied." }, false); await flush();
  let tree = app.render();
  assert.equal(picker(tree).props.disabled, false);
  assert.equal(picker(tree).props.value, "99");
  assert.match(text(tree), /Saved team \(99\)/);
  assert.match(text(tree), /selection is unchanged/);
  assert.doesNotMatch(text(tree), /no longer in this account/);
  assert.equal(saveTeam(tree).props.disabled, true);
  assert.equal(app.requests.length, 1, "failed enumeration must not save a different scope");
  picker(tree).props.onChange({ target: { value: "" } });
  saveTeam(app.render()).props.onClick();
  assert.deepEqual(JSON.parse(app.requests[1].init.body), { team_id: "" });
  app.requests[1].resolve({ selected_team_id: "" }); await flush();
  tree = app.render();
  assert.equal(picker(tree).props.value, "");
  assert.equal(refreshes, 1);
  app.unmount();
});

test("Cursor settings can explicitly save account usage after a transport failure", async () => {
  const app = mount("cursor-team-settings"); app.render();
  app.requests[0].reject(new Error("Network unavailable")); await flush();
  const tree = app.render();
  assert.equal(picker(tree).props.disabled, true);
  const recover = nodes(tree, n => n.type === "button" && text(n) === "Save account usage (automatic)")[0];
  assert.ok(recover);
  assert.equal(recover.props.style.minHeight, "44px");
  recover.props.onClick();
  assert.deepEqual(JSON.parse(app.requests[1].init.body), { team_id: "" });
  app.unmount();
});

test("Copilot provider section shows the effective login command and removes it after recovery", async () => {
  const command = "'/managed cache/CodexBarCLI' 'config' 'login' '--provider' 'copilot'";
  const failure = { provider: "copilot", code: "copilot_authorization", message: "No available fetch strategy for copilot.", setup: {
    command, shell: "POSIX shell", hint: "Copilot CLI sign-in and CodexBar authorization are separate. Run on the machine running Kandev, using the same operating-system user. Complete GitHub's device authorization, then refresh usage.",
  } };
  const app = mount("plugin-settings");
  let tree = await loadSettings(app, { providers: [], detected_providers: [{ provider: "copilot", via: "cli" }], unavailable: [failure] });
  let section = nodes(tree, n => n.props["data-provider-settings"] === "copilot")[0];
  assert.match(text(section), /Authorize Copilot in CodexBar/);
  assert.match(text(section), /same operating-system user/);
  const code = nodes(section, n => n.type === "code")[0];
  assert.equal(text(code), command);
  assert.equal(code.props.tabIndex, 0);
  assert.equal(code.props.style.whiteSpace, "pre-wrap");
  nodes(tree, n => n.type === "button" && text(n) === "Refresh usage")[0].props.onClick();
  app.requests.at(-1).resolve({ ...snapshot, detected_providers: [{ provider: "copilot", via: "cli" }], unavailable: [], providers: [
    { provider: "copilot", source: "api", windows: [{ label: "Premium interactions", utilization_pct: 12 }] },
  ] }); await flush();
  tree = app.render(); section = nodes(tree, n => n.props["data-provider-settings"] === "copilot")[0];
  assert.match(text(section), /Connected/);
  assert.match(text(section), /Premium interactions/);
  assert.doesNotMatch(text(section), /Authorize Copilot/);
  app.unmount();
});

test("Copilot service errors and Cursor team failures keep distinct recovery guidance", async () => {
  const app = mount("plugin-settings");
  const tree = await loadSettings(app, { providers: [], detected_providers: [{ provider: "copilot", via: "cli" }, { provider: "cursor", via: "app" }], unavailable: [
    { provider: "copilot", message: "HTTP 503 service unavailable" },
    { provider: "cursor", code: "cursor_team_lookup", account_usage_available: true, message: "Cursor Agent CLI's saved session is invalid. Run agent login again." },
  ] });
  const copilot = nodes(tree, n => n.props["data-provider-settings"] === "copilot")[0];
  assert.match(text(copilot), /Usage could not be read/);
  assert.match(text(copilot), /service, network, or source errors/);
  assert.doesNotMatch(text(copilot), /Authorize Copilot|Sign-in needed/);
  const cursor = nodes(tree, n => n.props["data-provider-settings"] === "cursor")[0];
  assert.match(text(cursor), /Selected team lookup failed/);
  assert.match(text(cursor), /CodexBar returned account usage/);
  assert.match(text(cursor), /For Desktop encryption on macOS, use Desktop Safe Storage/);
  assert.match(text(cursor), /For Agent CLI sessions, run agent login on the Kandev host/);
  assert.match(text(cursor), /enable Agent CLI Keychain on macOS if needed/);
  assert.match(text(cursor), /Session cookie is an alternative/);
  assert.ok(settingsInput(cursor, "cursor_desktop_keychain"));
  app.unmount();
});

test("Cursor settings failed save keeps the draft and saved selection distinct until retry succeeds", async () => {
  const app = mount("cursor-team-settings"); app.render();
  app.requests[0].resolve(teamList); await flush();
  picker(app.render()).props.onChange({ target: { value: "30677936" } });
  saveTeam(app.render()).props.onClick();
  app.requests[1].resolve({ error: "Could not save. Previous selection is unchanged." }, false); await flush();
  let tree = app.render();
  assert.match(text(tree), /Previous selection is unchanged/);
  assert.equal(picker(tree).props.value, "30677936");
  assert.equal(saveTeam(tree).props.disabled, false);
  picker(tree).props.onChange({ target: { value: "30677937" } });
  assert.equal(saveTeam(app.render()).props.disabled, true, "failed write didn't change the saved team");
  picker(app.render()).props.onChange({ target: { value: "30677936" } });
  saveTeam(app.render()).props.onClick();
  app.requests[2].resolve({ selected_team_id: "30677936" }); await flush();
  assert.match(text(app.render()), /Team saved/);
  app.unmount();
});

for (const saving of [false, true]) {
  test(`Cursor settings ignores ${saving ? "save" : "load"} completion after unmount`, async () => {
    const app = mount("cursor-team-settings"); app.render();
    if (saving) {
      app.requests[0].resolve(teamList); await flush();
      picker(app.render()).props.onChange({ target: { value: "30677936" } });
      saveTeam(app.render()).props.onClick();
    }
    app.unmount();
    const writes = app.writes;
    app.requests.at(-1).resolve(saving ? { selected_team_id: "30677936" } : teamList); await flush();
    assert.equal(app.writes, writes);
  });
}
for (const source of ["settings", "path"]) {
  test(`settings explains external ${source} updates`, async () => {
    const app = mount("plugin-settings"); app.render();
    app.requests.find(r => r.url === "config").resolve({ config: {} });
    app.requests[0].resolve({ ...snapshot, codexbar: { installed: true, source } }); await flush();
    assert.equal(nodes(app.render(), n => n.type === "button" && text(n) === "Update CodexBar").length, 0);
    assert.match(text(app.render()), /[Uu]pdate.*(externally|package manager)/);
    app.unmount();
  });
}

for (const fails of [false, true]) {
  test(`settings ignores update ${fails ? "failure" : "success"} after unmount`, async () => {
    const app = mount("plugin-settings");
    app.render();
    app.requests[0].resolve({ ...snapshot, codexbar: { installed: true, source: "download" } }); await flush();
    app.requests.find(r => r.url === "config").resolve({ config: {} }); await flush();
    nodes(app.render(), n => n.type === "button" && text(n) === "Update CodexBar")[0].props.onClick();
    app.unmount();
    const writes = app.writes, requests = app.requests.length;
    if (fails) app.requests.at(-1).reject(new Error("offline"));
    else app.requests.at(-1).resolve({ codexbar: { installed: true, source: "download", version: "1.0.0" } });
    await flush();
    assert.equal(app.writes, writes, "no state writes after unmount");
    assert.equal(app.requests.length, requests, "no providers request after unmount");
  });
}


for (const [slot, props] of [
  ["main-top-bar", {}],
  ["chat-top-bar", {}],
  ["app-status-bar-right", { presentation: "mobile-drawer" }],
  ["plugin-settings", {}],
]) {
  test(`${slot} expires daily spend at UTC midnight without a network update`, async () => {
    const midnight = Date.parse("2026-09-30T00:00:00Z");
    const app = mount(slot, props, "cursor", { now: midnight - 1000 });
    const data = { ...snapshot, status_bar_mode: "both", status_bar_providers: ["cursor"], providers: [{
      provider: "cursor", windows: [{ label: "Total Usage", utilization_pct: 25 }],
      daily_usage: { used: 12.34, currency: "USD", start_at: "2026-09-29T00:00:00Z", end_at: "2026-09-30T00:00:00Z" },
    }] };
    let tree;
    if (slot === "plugin-settings") tree = await loadSettings(app, data);
    else {
      app.render(); app.requests[0].resolve(data); await flush(); tree = app.render();
      if (slot !== "app-status-bar-right") { trigger(tree).props.onFocus(); tree = app.render(); }
    }
    assert.match(text(tree), /Daily Usage.*12\.34 spent/);
    const requests = app.requests.length;
    const writes = app.writes;
    app.advanceTo(midnight - 1);
    assert.equal(app.writes, writes, "no premature update");
    app.advanceTo(midnight);
    assert.ok(app.writes > writes, "day boundary triggers a render without a poll");
    assert.match(text(app.render()), /Daily UsageNot reported/);
    assert.equal(app.requests.length, requests, "expiry is local, not a provider fetch");
    app.unmount();
  });
}

for (const [slot, props] of [["main-top-bar", {}], ["app-status-bar-right", { presentation: "mobile-drawer" }], ["plugin-settings", {}]]) {
  test(`${slot} drops a reached omp limit at each reset without a network update`, async () => {
    const noon = Date.parse("2026-12-24T12:00:00Z");
    const app = mount(slot, props, "omp", { now: noon - 5000 });
    const reached = (account, label, reset) => ({ account, label, account_label: label, utilization_pct: 100, limit_reached: true, reset_at: new Date(reset).toISOString() });
    const data = { ...snapshot, status_bar_mode: "both", status_bar_providers: ["omp"], detected_providers: [{ provider: "omp", via: "cli" }], providers: [{
      provider: "omp", source: "omp", accounts: ["Claude", "Codex"], windows: [reached(1, "5-hour", noon), reached(2, "weekly", noon + 5000),
        { account: 2, label: "monthly", utilization_pct: 20, reset_at: new Date(noon + 30 * 864e5).toISOString() }],
    }] };
    let tree;
    if (slot === "plugin-settings") tree = await loadSettings(app, data, { omp_usage_enabled: "on" });
    else {
      app.render(); app.requests[0].resolve(data); await flush(); tree = app.render();
      if (slot === "main-top-bar") { trigger(tree).props.onFocus(); tree = app.render(); }
    }
    const tags = tree => nodes(tree, n => n.props["data-usage-account"]).map(box => (text(box).match(/Limit reached/g) || []).length);
    const requests = app.requests.length;
    assert.deepEqual(tags(tree), [1, 1]);
    for (const [at, expected] of [[noon, [0, 1]], [noon + 5000, [0, 0]]]) {
      const writes = app.writes;
      app.advanceTo(at);
      assert.ok(app.writes > writes, "the reset triggers a render");
      tree = app.render();
      assert.deepEqual(tags(tree), expected);
    }
    assert.match(text(tree), /100% used/, "the last reading stays");
    assert.equal(app.requests.length, requests);
    app.unmount();
    assert.equal(app.timeouts.size, 0);
  });
}

for (const [slot, props] of [["main-top-bar", {}], ["app-status-bar-right", { presentation: "mobile-drawer" }], ["plugin-settings", {}]]) {
  test(`${slot} drops a saved omp reset when it expires`, async () => {
    const noon = Date.parse("2026-12-24T12:00:00Z");
    const app = mount(slot, props, "omp", { now: noon - 5000 });
    const data = { ...snapshot, status_bar_mode: "both", status_bar_providers: ["omp"], detected_providers: [{ provider: "omp", via: "cli" }], providers: [{
      provider: "omp", source: "omp", accounts: ["Zai", "Codex"], windows: [1, 2].map(account => ({ account, label: "weekly", utilization_pct: 20, reset_at: new Date(noon + 36e5).toISOString() })),
      account_reset_credits: [null, { available_count: 1, credits: [{ status: "available", expires_at: new Date(noon).toISOString() }] }],
    }] };
    let tree;
    if (slot === "plugin-settings") tree = await loadSettings(app, data, { omp_usage_enabled: "on" });
    else {
      app.render(); app.requests[0].resolve(data); await flush(); tree = app.render();
      if (slot === "main-top-bar") { trigger(tree).props.onFocus(); tree = app.render(); }
    }
    assert.match(text(tree), /1 available/);
    const writes = app.writes;
    app.advanceTo(noon);
    assert.ok(app.writes > writes, "the expiry triggers a render");
    assert.match(text(app.render()), /0 available/);
    app.unmount();
  });
}

test("an omp reset between a render and its effects still updates the view", async () => {
  const noon = Date.parse("2026-12-24T12:00:00Z");
  const options = { now: noon - 5 };
  const app = mount("main-top-bar", {}, "omp", options);
  app.render();
  app.requests[0].resolve({ providers: [{ provider: "omp", accounts: ["Codex"], windows: [{ account: 1, label: "weekly", utilization_pct: 100, limit_reached: true, reset_at: new Date(noon).toISOString() }] }] });
  await flush();
  options.effectsAt = noon + 11;
  assert.match(trigger(app.render()).props.label || JSON.stringify(trigger(app.render()).props), /limit reached/);
  const writes = app.writes;
  app.advanceTo(noon + 11);
  assert.ok(app.writes > writes, "the missed reset is caught up at once");
  assert.doesNotMatch(JSON.stringify(trigger(app.render()).props), /limit reached/);
  assert.equal([...app.timeouts].length, 0, "and only once");
  app.unmount();
});

test("daily spend expiry timer is cancelled on unmount", async () => {
  const app = mount("plugin-settings", {}, "", { now: Date.parse("2026-09-29T23:59:59Z") });
  await loadSettings(app, { providers: [{ provider: "cursor", windows: [], daily_usage: { used: 1, currency: "USD", start_at: "2026-09-29T00:00:00Z", end_at: "2026-09-30T00:00:00Z" } }] });
  assert.equal(app.timeouts.size, 1);
  app.unmount();
  assert.equal(app.timeouts.size, 0);
  const writes = app.writes;
  app.advanceTo(Date.parse("2026-09-30T00:00:00Z"));
  assert.equal(app.writes, writes);
});

const openCodeReport = {
  providers: [{ provider: "opencodego", windows: [{ label: "Weekly", utilization_pct: 100 }] }],
  opencode_accounts: { active: "a", accounts: [{ id: "a", label: "Work" }, { id: "b", label: "Work" }] },
};

test("OpenCode switching clears old quota, ignores late reads and rechecks the shared account", async () => {
  const app = mount("main-top-bar");
  app.render();
  app.requests[0].resolve(openCodeReport); await flush();
  trigger(app.render()).props.onClick();
  const control = picker(app.render());
  assert.equal(control.props.value, "a");
  assert.deepEqual(nodes(control, n => n.type === "option").map(text), ["Work (1)", "Work (2)"]);
  [...app.intervals.values()][0]();
  const stale = app.requests.at(-1);
  control.props.onChange({ target: { value: "b" } });
  control.props.onChange({ target: { value: "b" } });
  assert.equal(app.requests.length, 3);
  assert.equal(app.requests[2].url, "webhooks/opencode-account");
  assert.equal(app.requests[2].init.method, "POST");
  assert.deepEqual(JSON.parse(app.requests[2].init.body), { id: "b", active: "a" });
  assert.doesNotMatch(text(app.render()), /100%/);
  app.requests[2].resolve({}); await flush();
  assert.equal(app.requests[3].url, "webhooks/providers");
  app.requests[3].resolve({ providers: [], opencode_accounts: { ...openCodeReport.opencode_accounts, active: "b" } });
  await flush();
  stale.resolve(openCodeReport); await flush();
  const tree = app.render();
  assert.equal(picker(tree).props.value, "b");
  assert.match(text(tree), /Quota unavailable/);
  assert.doesNotMatch(text(tree), /100%/);
  app.unmount();
});

test("OpenCode shows a retry after the new account quota fails to load", async () => {
  const app = mount("main-top-bar");
  app.render();
  app.requests[0].resolve(openCodeReport); await flush();
  trigger(app.render()).props.onClick();
  picker(app.render()).props.onChange({ target: { value: "b" } });
  app.requests.at(-1).resolve({}); await flush();
  assert.match(text(app.render()), /Checking quota/);

  app.requests.at(-1).reject(new Error("offline")); await flush();
  const tree = app.render();
  assert.doesNotMatch(text(tree), /Checking quota|100%/);
  assert.match(text(tree), /Quota unavailable/);
  const retry = nodes(tree, n => n.type === "button" && text(n) === "Refresh")[0];
  assert.equal(retry.props.disabled, false);
  retry.props.onClick();
  assert.equal(app.requests.at(-1).url, "webhooks/providers?refresh=1");
  app.unmount();
});

test("OpenCode settings reconcile rejected switches without optimistic activation", async () => {
  const app = mount("plugin-settings");
  const tree = await loadSettings(app, openCodeReport, { opencodego_login: "v2_oauth" });
  const account = t => nodes(t, n => n.props["aria-label"] === "Shared OpenCode account")[0];
  account(tree).props.onChange({ target: { value: "b" } });
  app.requests.at(-1).resolve({ error: "OpenCode accounts changed." }, false); await flush();
  assert.equal(app.requests.at(-1).url, "webhooks/providers?refresh=1");
  app.requests.at(-1).resolve(openCodeReport); await flush();
  const updated = app.render();
  assert.match(text(updated), /OpenCode accounts changed/);
  assert.equal(account(updated).props.value, "a");
  app.unmount();
});

for (const fails of [false, true]) {
  test(`shared account switch during CodexBar update preserves ${fails ? "failure" : "success"} cleanup`, async () => {
    const app = mount("plugin-settings");
    const report = { ...openCodeReport, codexbar: { installed: true, source: "download" } };
    const tree = await loadSettings(app, report, { opencodego_login: "v2_oauth" });
    const update = t => nodes(t, n => n.type === "button" && text(n) === "Update CodexBar")[0];
    const account = t => nodes(t, n => n.props["aria-label"] === "Shared OpenCode account")[0];
    // Invoke the shared picker handler as another mounted view would while
    // Settings has disabled its own controls.
    const switchAccount = account(tree).props.onChange;
    update(tree).props.onClick();
    const pendingUpdate = app.requests.at(-1);
    assert.equal(pendingUpdate.url, "webhooks/update");
    switchAccount({ target: { value: "b" } });
    app.requests.at(-1).resolve({}); await flush();
    assert.match(text(app.render()), /Updating/);
    if (fails) pendingUpdate.reject(new Error("offline"));
    else pendingUpdate.resolve({ codexbar: report.codexbar, message: "Update complete" });
    await flush();
    assert.match(text(app.render()), fails ? /offline/ : /Update complete/);
    assert.equal(update(app.render()).props.disabled, false);
    assert.equal(app.requests.at(-1).url, "webhooks/providers");
    app.requests.at(-1).resolve({ ...report, opencode_accounts: { ...report.opencode_accounts, active: "b" } });
    await flush();
    assert.equal(account(app.render()).props.value, "b");
    app.unmount();
  });
}

for (const count of [0, 1, 2]) {
  test(`OpenCode offers switching only for multiple accounts (${count} saved)`, async () => {
    const data = { ...openCodeReport, opencode_accounts: {
      active: count ? "a" : "", accounts: openCodeReport.opencode_accounts.accounts.slice(0, count),
    } };
    const settings = mount("plugin-settings");
    const settingsTree = await loadSettings(settings, data, { opencodego_login: "v2_oauth" });
    const controls = tree => nodes(tree, n => n.props["aria-label"] === "Shared OpenCode account");
    assert.equal(controls(settingsTree).length, count > 1 ? 1 : 0);
    settings.unmount();

    const app = mount("main-top-bar");
    app.render(); app.requests[0].resolve(data); await flush();
    trigger(app.render()).props.onClick();
    const tree = app.render();
    const advanced = nodes(tree, n => n.type === "details" && text(n).includes("Advanced"));
    assert.equal(advanced.length, count > 1 ? 1 : 0);
    assert.equal(controls(tree).length, advanced.length);
    if (count > 1) {
      assert.ok(!advanced[0].props.open);
      assert.equal(controls(advanced[0]).length, 1);
      assert.ok(text(tree).indexOf("Weekly") < text(tree).indexOf("Advanced"));
    }
    app.unmount();
  });
}

const sessionRequests = app => app.requests.filter(r => r.url.startsWith("webhooks/session-provider"));

async function mountSession(data, saved = "claude") {
  const app = mount("chat-top-bar", { taskId: "t1", activeSessionId: "s1" }, saved);
  app.render();
  app.requests[0].resolve(data);
  await flush();
  app.render();
  return app;
}
const label = tree => trigger(tree).props.label;

test("the top bar ignores the session when following is turned off", async () => {
  const app = await mountSession({ ...snapshot, follow_session: false });
  assert.equal(sessionRequests(app).length, 0);
  assert.match(label(app.render()), /17%/);
});

test("following shows each session's provider until a tab is picked", async () => {
  const app = await mountSession({ ...snapshot, follow_session: true });
  assert.equal(sessionRequests(app)[0].url, "webhooks/session-provider?task_id=t1&active=s1");
  sessionRequests(app)[0].resolve({ provider: "codex" });
  await flush();
  assert.match(label(app.render()), /61%/);
  assert.equal(app.saved, "claude", "following does not overwrite the saved tab");

  app.render({ taskId: "t2", activeSessionId: "s2" });
  sessionRequests(app)[1].resolve({ provider: "claude" });
  await flush();
  assert.match(label(app.render()), /17%/);
});

test("following keeps the saved tab when the session has no usage card", async () => {
  for (const provider of ["", "gemini"]) {
    const app = await mountSession({ ...snapshot, follow_session: true }, "codex");
    sessionRequests(app)[0].resolve({ provider });
    await flush();
    assert.match(label(app.render()), /61%/);
  }
});

const limit = (label, utilization_pct, more) => ({ label, utilization_pct, ...more });
async function topBarTrigger(provider, mode, options, thresholds = {}) {
  const app = mount("main-top-bar", undefined, "", options);
  app.render();
  app.requests[0].resolve({ providers: [provider], top_bar_mode: mode, warn_threshold: 75, high_threshold: 90, ...thresholds });
  await flush();
  const tree = app.render();
  return { app, tree, button: trigger(tree) };
}
const ringArcs = tree => nodes(tree, n => n.type === "circle" && n.props.strokeDasharray).map(n => n.props.stroke);
const ringCount = tree => nodes(tree, n => n.props["data-limit-rings"]).flatMap(n => nodes(n, c => c.type === "g")).length;
const INDIGO = "#8085e6", TEAL = "#1f9e8f", AMBER = "#e0a95e", CORAL = "#d97b6c", GRAY = "#8a8f9c";

test("the top bar keeps the single highest limit until another display is chosen", async () => {
  const claude = { provider: "claude", windows: [limit("5-hour", 80), limit("weekly", 28)] };
  for (const mode of [undefined, "highest", "unexpected"]) {
    const { app, button } = await topBarTrigger(claude, mode);
    assert.equal(button.type, app.Action);
    assert.equal(button.props.text, "80%");
    app.unmount();
  }
});

test("rings and percentages show each limit with its own warning color", async () => {
  const claude = { provider: "claude", windows: [
    limit("weekly", 93), limit("5-hour", 22), limit("Fable only", 99, { scoped: true }),
  ] };
  const rings = await topBarTrigger(claude, "rings");
  assert.equal(rings.button.type, "button");
  assert.deepEqual(ringArcs(rings.button), [INDIGO, CORAL], "5-hour is outside although it is reported last");
  assert.equal(text(rings.button), "");
  assert.match(rings.button.props["aria-label"], /5-hour 22% · weekly 93%/);
  assert.equal(rings.button.props["data-provider-usage-legacy"], undefined, "current hosts size the Button themselves");

  const percentages = await topBarTrigger(claude, "percentages");
  assert.equal(ringCount(percentages.button), 0);
  assert.equal(text(percentages.button), "5h 22%wk 93%");

  const both = await topBarTrigger(claude, "both");
  assert.equal(ringCount(both.button), 2);
  assert.equal(text(both.button), "5h 22%wk 93%");
});

test("the top-bar limits adapt to what each provider reports", async () => {
  const cases = [
    ["one weekly limit", { provider: "codex", windows: [limit("weekly", 39)] }, [TEAL], "wk 39%"],
    ["daily and weekly", { provider: "devin", windows: [limit("daily", 24), limit("weekly", 63)] }, [INDIGO, TEAL], "Dvday 24%wk 63%"],
    ["three limits", { provider: "opencodego", windows: [limit("5-hour", 5), limit("weekly", 2), limit("monthly", 78)] }, [INDIGO, AMBER], "5h 5.0%wk 2.0%mo 78%"],
    ["no time window", { provider: "cursor", windows: [limit("Total Usage", 27), limit("API Usage", 100, { scoped: true })] }, [GRAY], "27%"],
    ["only a scoped limit", { provider: "gemini", windows: [limit("Flash weekly", 12, { scoped: true })] }, [TEAL], "wk 12%"],
    ["the most used quota group", { provider: "antigravity", windows: [], antigravity_quota_groups: [
      { label: "Gemini", limits: [limit("Weekly", 52), limit("5-hour", 41)] },
      { label: "Claude + GPT", limits: [limit("Weekly", 10), limit("5-hour", 45)] },
    ] }, [INDIGO, TEAL], "5h 41%wk 52%"],
    ["the most used account", { provider: "omp", windows: [
      limit("Claude 5-hour", 70, { account: 1, account_label: "5-hour" }), limit("Codex 5-hour", 10, { account: 2, account_label: "5-hour" }),
      limit("Codex weekly", 95, { account: 2, account_label: "weekly" }),
    ] }, [INDIGO, CORAL], "5h 10%wk 95%"],
  ];
  for (const [name, provider, colors, percentages] of cases) {
    const { button } = await topBarTrigger(provider, "both");
    assert.deepEqual(ringArcs(button), colors, name);
    assert.equal(text(button), percentages, name);
  }
});

test("an unused limit keeps its empty ring and an ended one is left out", async () => {
  const now = Date.parse("2026-12-29T12:00:00Z");
  const usage = { provider: "claude", windows: [limit("5-hour", 0), limit("weekly", 28)] };
  const unused = await topBarTrigger(usage, "rings", { now });
  assert.equal(ringCount(unused.button), 2);
  assert.deepEqual(ringArcs(unused.button), [TEAL]);
  usage.windows[0] = limit("5-hour", 20, { reset_at: "2026-12-29T11:00:00Z" });
  const ended = await topBarTrigger(usage, "rings", { now });
  assert.equal(ringCount(ended.button), 1);
});

test("a limit the provider calls reached turns coral below 100%", async () => {
  const { button } = await topBarTrigger({ provider: "omp", windows: [limit("5-hour", 60, { limit_reached: true }), limit("weekly", 20)] }, "rings");
  assert.deepEqual(ringArcs(button), [CORAL, TEAL]);
});

test("balances and unreported usage look the same in every top-bar display", async () => {
  const balance = await topBarTrigger({ provider: "deepseek", windows: [], balance: { status: "available", amount: "$12.40" } }, "both");
  assert.equal(balance.button.type, balance.app.Action);
  assert.equal(balance.button.props.text, "$12.40");
  const partial = await topBarTrigger({ provider: "antigravity", windows: [], antigravity_quota_groups: [
    { label: "Claude + GPT", limits: [limit("Weekly", 10)] },
  ] }, "both");
  assert.equal(partial.button.type, partial.app.Action);
  assert.equal(partial.button.props.text, undefined);
});

test("the usage panel shows ring colors only when rings are on", async () => {
  const claude = { provider: "claude", windows: [limit("5-hour", 80), limit("weekly", 28), limit("Fable only", 0, { scoped: true })] };
  const antigravity = { provider: "antigravity", windows: [], antigravity_quota_groups: [
    { label: "Gemini", limits: [limit("Weekly", 52), limit("5-hour", 41)] },
    { label: "Claude + GPT", limits: [limit("Weekly", 10), limit("5-hour", 45)] },
  ] };
  for (const [provider, mode, expected] of [
    // The 5-hour ring is at 80%, past the 75% warning, so its dot is amber like the ring.
    [claude, "rings", [AMBER, TEAL]], [claude, "both", [AMBER, TEAL]], [claude, "percentages", []], [claude, "highest", []],
    [antigravity, "rings", [INDIGO, TEAL]],
  ]) {
    const { app, button } = await topBarTrigger(provider, mode);
    button.props.onClick();
    const dots = nodes(app.render(), n => n.props["data-ring-dot"]).map(n => n.props["data-ring-dot"]);
    assert.deepEqual(dots, expected, provider.provider + " " + mode);
    app.unmount();
  }
});

test("an older host sizes the rings button like its other top-bar button", async () => {
  const { button } = await topBarTrigger({ provider: "codex", windows: [limit("weekly", 39)] }, "rings", { actionsSupported: false });
  assert.equal(button.props["data-provider-usage-legacy"], "true");
  assert.equal(button.props["data-provider-usage-mode"], "pill");
});

test("settings offer every top-bar display with a preview and save the choice", async () => {
  const app = mount("plugin-settings");
  let tree = await loadSettings(app, snapshot);
  const radios = () => nodes(settingsInput(tree, "display_top_bar_mode"), n => n.type === "input");
  assert.deepEqual(radios().map(n => [n.props.value, n.props.checked]), [["highest", true], ["rings", false], ["percentages", false], ["both", false]]);
  assert.equal(nodes(tree, n => n.props["data-top-bar-preview"]).length, 4);
  radios()[1].props.onChange();
  tree = app.render();
  assert.equal(radios()[1].props.checked, true);
  saveSettings(tree).props.onClick();
  app.requests.at(-1).resolve({ config: {} }); // the save re-reads the config first
  await flush();
  assert.equal(JSON.parse(app.requests.at(-1).init.body).config.display_top_bar_mode, "rings");
  app.unmount();
});

test("untimed limits each keep their ring and percentage", async () => {
  const copilot = { provider: "copilot", windows: [limit("Premium interactions", 40), limit("Chat", 20)] };
  const rings = await topBarTrigger(copilot, "rings");
  assert.equal(ringCount(rings.button), 2, "both untimed limits get a ring");
  assert.deepEqual(ringArcs(rings.button), [INDIGO, TEAL]);
  const percentages = await topBarTrigger(copilot, "percentages");
  assert.match(text(percentages.button), /Premium interactions 40%/);
  assert.match(text(percentages.button), /Chat 20%/);
});

test("a timed limit still merges duplicates by duration", async () => {
  const usage = { provider: "claude", windows: [limit("5-hour", 10, { window_seconds: 18000 }), limit("5-hour copy", 30, { window_seconds: 18000 }), limit("weekly", 5, { window_seconds: 604800 })] };
  const { button } = await topBarTrigger(usage, "percentages");
  assert.match(text(button), /5h 30%/, "the more used 5-hour window is kept");
  assert.doesNotMatch(text(button), /10%/);
});
