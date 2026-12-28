// Render the real bundle with React and synthetic provider data. No provider
// account, credential store, or local CLI is accessed.
import assert from "node:assert/strict";
import { readFileSync, mkdirSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const deps = path.resolve(process.env.BROWSER_DEPS_DIR || path.join(repo, ".build/browser-tools"));
const require = createRequire(path.join(deps, "package.json"));
const { build } = require("esbuild");
const { chromium, expect } = require("@playwright/test");
const output = path.join(repo, ".build/provider-panel");
mkdirSync(output, { recursive: true });
const source = readFileSync(process.env.PLUGIN_UI_BUNDLE || path.join(repo, "ui/bundle.js"), "utf8");
const app = await build({ stdin: { contents: `
  import React from "react";
  import { createRoot } from "react-dom/client";
  const host = { React, jsx: React.createElement, ui: {
    Button: ({variant, size, children, ...props}) => React.createElement('button', props, children),
    Card: ({children, ...props}) => React.createElement('article', props, children),
    Action: ({label, icon, text, tooltip, ...props}) => React.createElement('button', {...props, 'aria-label':label}, icon, text),
  }, api: {fetch: (url, init) => fetch('https://fixture.invalid/' + url, init)} };
  const components = new Map();
  window.fixturePlugin.initialize({registerComponent: (name, component) => components.set(name, component)}, host);
  const root = createRoot(document.getElementById('app'));
  window.renderView = (slot, slotProps = {}) => root.render(React.createElement(components.get(slot), {key:slot, slotProps}));
`, resolveDir: deps }, bundle: true, write: false, format: "iife", platform: "browser",
  define: { "process.env.NODE_ENV": '"production"' } });
const browser = await chromium.launch({ headless: true });
const results = [];
try {
  for (const phone of [false, true]) {
    const context = await browser.newContext({ viewport: phone ? {width:390,height:844} : {width:1280,height:900},
      isMobile:phone, hasTouch:phone, deviceScaleFactor:1 });
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    const now = new Date().toISOString();
    const reset = new Date(Date.now() + 28 * 86400000).toISOString();
    const providers = [
      {provider:"codex",plan:"Pro",windows:[{label:"5-hour",utilization_pct:17}]},
      {provider:"copilot",plan:"Business",windows:[],copilot_credits:{used:3313,allowance:25000,allowance_source:"settings",reset_at:reset}},
      {provider:"cursor",plan:"Cursor Team",windows:[{label:"Total Usage",utilization_pct:4.3}]},
      {provider:"antigravity",plan:"Google AI Pro",windows:[],antigravity_quota_groups:[
        {label:"Gemini",models:["Gemini 4 Neon","Gemini 4 Carbon","Gemini 4 Hydrogen"],limits:[
          {label:"Weekly",utilization_pct:51.85,reset_at:reset},
          {label:"5-hour",utilization_pct:40.7,reset_at:new Date(Date.now()+3*3600000).toISOString()},
        ]},
        {label:"Claude + GPT",limits:[
          {label:"Weekly",utilization_pct:0},{label:"5-hour",utilization_pct:0},
        ]},
      ]},
      {provider:"claude",windows:[{label:"5-hour",utilization_pct:30}]},
      {provider:"augment",windows:[],detail:"1,234 credits this month"},
    ].map(p => ({...p,fetched_at:now}));
    const data = {providers,detected_providers:providers.map(p=>({provider:p.provider,via:"cli"})),
      generated_at:now,codexbar:{installed:true,version:"0.83.0"},status_bar_providers:["copilot"],
      status_bar_mode:"both",warn_threshold:75,high_threshold:90};
    await context.route("https://fixture.invalid/**", async route => {
      const endpoint = new URL(route.request().url()).pathname.slice(1).split("?")[0];
      if (endpoint === "webhooks/opencode-account" && route.request().method() === "POST") {
        assert.deepEqual(route.request().postDataJSON(), { active: "fixture-a", id: "fixture-b" });
        data.opencode_accounts.active = "fixture-b";
        data.providers.find(p => p.provider === "opencodego").windows = [
          { label: "5-hour", utilization_pct: 12 },
          { label: "Weekly", utilization_pct: 34 },
          { label: "Monthly", utilization_pct: 48 },
        ];
        return route.fulfill({ json: {}, headers: { "Access-Control-Allow-Origin": "*" } });
      }
      const body = endpoint === "config" ? {config:{opencodego_login:"v2_oauth",copilot_monthly_credits:25000,display_status_bar_mode:"both",display_tab_percentage:"off"}} : data;
      await route.fulfill({contentType:"application/json",headers:{"Access-Control-Allow-Origin":"*"},body:JSON.stringify(body)});
    });
    await page.setContent(`<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1"><style>
      :root{--background:#1c1c1e;--foreground:#e4e4e7;--muted:#29292d;--muted-foreground:#9a9aa2;--border:#34343a;--ring:#8186ec}
      *{box-sizing:border-box}body{margin:0;background:#151517;color:var(--foreground);font:14px system-ui}
      main{padding:24px;max-width:1100px;margin:auto}button,input,select{font:inherit}
      button{border:1px solid var(--border);border-radius:8px;background:var(--background);color:inherit;padding:8px 12px;cursor:pointer}
      #provider-usage-topbar{display:inline-flex;gap:8px;align-items:center;min-height:44px}
      article{border:1px solid var(--border);border-radius:10px;background:var(--background)}
    </style><main id="app"></main>`);
    await page.addScriptTag({content:"window.registerKandevPlugin = (_id, plugin) => window.fixturePlugin = plugin;"});
    await page.addScriptTag({content:source});
    await page.addScriptTag({content:app.outputFiles[0].text});
    await page.evaluate(phone => window.renderView("main-top-bar", phone ? {presentation:"mobile"} : {}), phone);
    const trigger = page.locator("#provider-usage-topbar");
    await expect(trigger).toHaveText("17%");
    if (phone) await trigger.tap(); else await trigger.focus();
    const tabs = page.getByRole("group", {name:"Usage providers",exact:true});
    await tabs.waitFor();
    const initialPanel = page.locator("[data-provider-usage-panel] article");
    const panelBox = await initialPanel.boundingBox();
    const tabLayout = await tabs.evaluate(node => ({width:node.clientWidth, contentWidth:node.scrollWidth, flexWrap:getComputedStyle(node).flexWrap}));
    assert.equal(tabLayout.flexWrap, "wrap", "provider tabs wrap only when the viewport cannot hold them all");
    assert.ok(tabLayout.contentWidth <= tabLayout.width + 1, "all provider tabs fit without horizontal scrolling");
    if (!phone) assert.ok(panelBox.width > 272, "the panel expands to fit all provider tabs");
    const tabBoxes = await tabs.getByRole("button").evaluateAll(nodes => nodes.map(node => {
      const box = node.getBoundingClientRect();
      return {left:box.left, right:box.right, top:box.top};
    }));
    for (const box of tabBoxes) {
      assert.ok(box.left >= panelBox.x - 1 && box.right <= panelBox.x + panelBox.width + 1, "every provider tab fits inside the panel");
    }
    if (!phone) {
      assert.ok(tabBoxes.every(box => Math.abs(box.top - tabBoxes[0].top) < 1),
        "desktop tabs stay on one row when the panel expands");
    }
    if (!phone) {
      const claudeTab = tabs.getByRole("button", {name:"Claude", exact:true});
      await claudeTab.dragTo(tabs.getByRole("button", {name:"Codex / OpenAI", exact:true}));
      await expect(tabs.getByRole("button").first()).toHaveAttribute("data-provider", "claude");
      await claudeTab.focus();
      for (let i = 0; i < 4; i++) {
        await page.keyboard.press("Alt+ArrowRight");
        assert.equal(
          await page.evaluate(() => document.activeElement && document.activeElement.getAttribute("data-provider")),
          "claude",
          "keyboard focus follows the moved provider tab",
        );
      }
      const restored = await tabs.getByRole("button").evaluateAll(nodes => nodes.map(node => node.dataset.provider));
      assert.deepEqual(restored, ["codex", "copilot", "cursor", "antigravity", "claude", "augment"],
        "drag-and-drop and Alt+Arrow reorder provider tabs");
    }
    const antigravityTab = tabs.getByRole("button", {name:"Antigravity",exact:true});
    if (phone) await antigravityTab.tap(); else await antigravityTab.click();
    await expect(trigger).toHaveText("52%");
    await expect(tabs.getByRole("button", {name:"Antigravity",exact:true})).toHaveAttribute("aria-pressed", "true");
    assert.ok(await tabs.getByRole("button", {name:"Antigravity",exact:true}).locator("svg").count());
    assert.equal(await tabs.getByRole("button", {name:"Gemini",exact:true}).count(), 0);
    const gemini = page.locator('[data-antigravity-quota-group="Gemini"]');
    const geminiFiveHour = await gemini.getByText("5-hour", {exact:true}).boundingBox();
    const geminiWeekly = await gemini.getByText("Weekly", {exact:true}).boundingBox();
    assert.ok(geminiFiveHour.y < geminiWeekly.y, "shorter Antigravity limits render first");
    const weekly = gemini.getByRole("meter", {name:"Gemini Weekly usage"});
    await expect(weekly).toHaveAttribute("aria-valuetext", "52% used");
    await expect(weekly).toHaveAttribute("aria-valuenow", "51.85");
    assert.equal(await weekly.locator(":scope > div").evaluate(node => node.style.width), "51.85%");
    await expect(gemini.getByText("41% used", {exact:true})).toBeVisible();
    await expect(gemini.getByText("Gemini 4 Neon", {exact:true})).toBeHidden();
    const models = gemini.getByText("Models included", {exact:true});
    if (phone) assert.ok((await models.boundingBox()).height >= 44);
    await page.screenshot({path:path.join(output,phone?"phone-antigravity.png":"desktop-antigravity.png"),fullPage:true});
    if (phone) await models.tap(); else await models.press("Enter");
    await expect(gemini.getByText("Gemini 4 Neon", {exact:true})).toBeVisible();
    const partner = page.locator('[data-antigravity-quota-group="Claude + GPT"]');
    await expect(partner.getByText("Both limits available", {exact:true})).toBeVisible();
    const partnerSummary = partner.locator(":scope > summary");
    if (phone) await partnerSummary.tap(); else await partnerSummary.press("Enter");
    await expect(partner.getByText("0% used", {exact:true})).toHaveCount(2);
    const partnerFiveHour = await partner.getByText("5-hour", {exact:true}).boundingBox();
    const partnerWeekly = await partner.getByText("Weekly", {exact:true}).boundingBox();
    assert.ok(partnerFiveHour.y < partnerWeekly.y, "shorter limits render first in every Antigravity group");

    data.tab_percentage = true;
    data.providers = providers.map(provider => provider.provider === "antigravity" ? {
      ...provider,
      antigravity_quota_groups:[
        {label:"Gemini",limits:[{label:"Weekly",utilization_pct:0,usage_unknown:true,reset_at:reset}]},
        {label:"Claude + GPT",limits:[{label:"Reported limit",utilization_pct:0}]},
      ],
    } : provider);
    const refresh = page.getByRole("button", {name:"Refresh",exact:true});
    await refresh.click();
    await expect(trigger).toHaveAccessibleName("Provider usage · Gemini quota unavailable");
    await expect(trigger).toHaveText("");
    await expect(trigger.locator("svg")).toBeVisible();
    const iconTab = tabs.getByRole("button", {name:"Antigravity · Gemini quota unavailable",exact:true});
    await expect(iconTab).toHaveText("");
    await expect(iconTab.locator("svg")).toBeVisible();

    data.providers.find(provider => provider.provider === "antigravity").antigravity_last_reported = {
      utilization_pct:51.85,reset_at:reset,
    };
    await refresh.click();
    const unavailable = "Gemini quota unavailable · Last reported usage 52%";
    await expect(trigger).toHaveText("52%");
    await expect(trigger).toHaveAccessibleName("Provider usage · " + unavailable);
    await expect(tabs.getByRole("button", {name:"Antigravity · " + unavailable,exact:true})).toHaveText("52%");
    await expect(page.getByText(unavailable, {exact:true})).toBeVisible();
    await expect(gemini.getByText("Not reported", {exact:true})).toBeVisible();
    await expect(gemini.getByText(/^resets in /)).toBeVisible();
    await expect(gemini.getByRole("meter")).toHaveCount(0);
    await expect(partner.getByRole("meter", {name:"Claude + GPT Reported limit usage"})).toHaveAttribute("aria-valuetext", "0% used");
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    await page.screenshot({path:path.join(output,phone?"phone-antigravity-partial.png":"desktop-antigravity-partial.png"),fullPage:true});
    data.tab_percentage = false;
    data.providers = providers;
    await refresh.click();
    await expect(trigger).toHaveText("52%");
    await expect(page.getByText(/Gemini quota unavailable/)).toHaveCount(0);

    const copilotTab = tabs.getByRole("button", {name:"GitHub Copilot",exact:true});
    if (phone) await copilotTab.tap(); else await copilotTab.click();
    await expect(trigger).toHaveText("13%");
    await page.getByText("3,313 / 25,000 AI credits", {exact:true}).waitFor();
    await expect(page.getByRole("meter", {name:"AI credit allowance used",exact:true})).toHaveAttribute("aria-valuenow", "3313");
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    if (phone) assert.ok((await tabs.getByRole("button").first().boundingBox()).height >= 44);
    await page.screenshot({path:path.join(output,phone?"phone-overlay.png":"desktop-overlay.png"),fullPage:true});

    data.providers = [["claude",100], ["codex",6], ["augment",20], ["opencodego",100]].map(([provider, utilization_pct]) => ({
      provider, fetched_at:now, windows:[{label:"5-hour", utilization_pct}],
    }));
    await page.getByRole("button", {name:"Refresh",exact:true}).click();
    await expect(tabs.getByRole("button", {name:"OpenCode",exact:true})).toHaveText("OpenCode");
    if (!phone) await tabs.hover();
    const fourTabs = await tabs.evaluate(node => ({
      width:node.clientWidth, contentWidth:node.scrollWidth,
    }));
    assert.ok(fourTabs.contentWidth <= fourTabs.width + 1, "four provider tabs fit without scrolling");
    data.opencode_accounts = { active: "fixture-a", accounts: [
      { id: "fixture-a", label: "Personal" }, { id: "fixture-b", label: "Work" },
    ] };
    data.tab_percentage = true;
    await page.getByRole("button", {name:"Refresh",exact:true}).click();
    const percentTab = tabs.getByRole("button", {name:"OpenCode · 100% used",exact:true});
    await expect(percentTab).toHaveText("100%");
    await expect(percentTab.locator("svg")).toBeVisible();
    await percentTab.click();
    const account = page.getByLabel("Shared OpenCode account");
    const panel = page.locator("[data-provider-usage-panel] article");
    const advanced = panel.getByText("Advanced", { exact: true });
    const capture = (name, element = panel) => element.screenshot({
      path: path.join(output, (phone ? "phone-" : "desktop-") + name + ".png"),
    });
    await expect(account).toBeHidden();
    await advanced.click();
    await expect(account).toBeVisible();
    await expect(account).toHaveValue("fixture-a");
    await expect(account).toHaveCSS("appearance", "none");
    await expect(account).toHaveCSS("padding-inline-end", "32px");
    const accountArrow = account.locator("+ span");
    await expect(accountArrow).toHaveCSS("inset-inline-end", "14px");
    await expect(accountArrow).toHaveCSS("pointer-events", "none");
    await account.selectOption("fixture-b");
    await expect(trigger).toHaveText("48%");
    await expect(account).toHaveValue("fixture-b");
    if (await account.isVisible()) await advanced.click();
    await capture("opencode-collapsed");
    await advanced.click();
    await expect(account).toBeVisible();
    await capture("opencode");
    const both = data.opencode_accounts;
    data.opencode_accounts = { active: "fixture-b", accounts: [both.accounts[1]] };
    await refresh.click();
    await expect(advanced).toHaveCount(0);
    await expect(account).toHaveCount(0);
    await capture("opencode-single");
    data.opencode_accounts = both;
    await page.evaluate(() => window.renderView("plugin-settings"));
    const openCodeSettings = page.locator('[data-provider-settings="opencodego"]');
    await openCodeSettings.locator(":scope > summary").click();
    await expect(account).toBeVisible();
    await expect(account).toHaveValue("fixture-b");
    await capture("opencode-settings", openCodeSettings);
    data.opencode_accounts = { active: "fixture-b", accounts: [both.accounts[1]] };
    await page.getByRole("button", {name:"Refresh usage",exact:true}).click();
    await expect(account).toHaveCount(0);
    delete data.opencode_accounts;
    data.tab_percentage = false;
    data.providers = providers;
    await page.evaluate(phone => window.renderView("main-top-bar", phone ? {presentation:"mobile"} : {}), phone);
    if (phone) await trigger.tap(); else await trigger.focus();
    await copilotTab.click();
    await page.evaluate(() => window.renderView("plugin-settings"));
    await page.locator('#provider-usage-settings[data-ready="true"]').waitFor();
    const refreshInterval = page.getByLabel("Refresh every (minutes)", {exact:true});
    const statusBar = page.getByLabel("Status bar", {exact:true});
    const statusProviders = page.locator("#provider-setting-display_pill_providers");
    const providersSummary = statusProviders.locator(":scope > summary");
    const tabLabels = page.getByLabel("Provider tab labels", {exact:true});
    await expect(tabLabels).toHaveValue("off");
    const preview = page.locator('[data-provider-settings="antigravity"] [data-settings-summary-preview]');
    await expect(preview).toContainText("52% used");
    const heights = await Promise.all([refreshInterval, tabLabels, statusBar, statusProviders]
      .map(async control => (await control.boundingBox()).height));
    assert.deepEqual(heights, [44,44,44,44], "closed shared settings controls share a 44px height");
    for (const trigger of [statusBar, providersSummary]) {
      const styles = await trigger.evaluate(node => {
        const style = getComputedStyle(node);
        const nativeSelect = node.matches("select");
        const arrow = getComputedStyle(nativeSelect ? node.parentElement : node, "::after");
        return { appearance: nativeSelect ? style.appearance : "none", padding: parseFloat(style.paddingInlineEnd),
          inset: parseFloat(arrow.insetInlineEnd), width: parseFloat(arrow.width), pointerEvents: arrow.pointerEvents };
      });
      assert.equal(styles.appearance, "none");
      assert.ok(styles.inset >= 10 && styles.padding >= styles.inset + styles.width, "chevron fits inside the end padding");
      assert.equal(styles.pointerEvents, "none");
    }
    await statusBar.selectOption("meter");
    if (phone) await providersSummary.tap(); else await providersSummary.press("Space");
    await expect(statusProviders).toHaveAttribute("open", "");
    await statusProviders.getByRole("checkbox", {name:"Codex / OpenAI",exact:true}).check();
    await expect(providersSummary).toHaveText("Selected provider, Codex / OpenAI");
    await page.getByRole("button", {name:"Discard changes",exact:true}).click();
    await expect(statusBar).toHaveValue("both");
    await expect(providersSummary).toHaveText("Selected provider");
    if (phone) await providersSummary.tap(); else await providersSummary.press("Space");
    const copilot = page.locator('[data-provider-settings="copilot"]');
    await copilot.locator(":scope > summary").click();
    await copilot.getByText("3,313 / 25,000 AI credits",{exact:true}).waitFor();
    await expect(page.getByLabel("Included AI credits",{exact:true})).toHaveValue("25000");
    await page.screenshot({path:path.join(output,phone?"phone-settings.png":"desktop-settings.png"),fullPage:true});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    await page.evaluate(() => window.renderView("app-status-bar-right", {presentation:"mobile-drawer"}));
    await page.getByText("3,313 / 25,000 AI credits", {exact:true}).waitFor();
    for (const used of [3313, 0]) {
      data.providers.find(p => p.provider === "copilot").copilot_credits = {used};
      await page.evaluate(() => window.renderView("main-top-bar"));
      await page.getByRole("button", {name:"Provider usage",exact:true}).waitFor();
      await page.evaluate(() => window.renderView("app-status-bar-right", {presentation:"mobile-drawer"}));
      await expect(page.getByText("AI credit usage", {exact:true})).toBeVisible();
      await expect(page.getByText(used.toLocaleString("en-US") + " AI credits", {exact:true})).toBeVisible();
      await expect(page.getByText("Usage unavailable", {exact:true})).toHaveCount(0);
      await page.screenshot({path:path.join(output,(phone?"phone":"desktop") + "-credits-" + used + ".png"),fullPage:true});
    }
    assert.deepEqual(errors, []);
    results.push({viewport:phone?"390×844 touch emulation":"1280×900 desktop",browser:browser.version(),status:"passed",
      checks:["panel expands to fit provider tabs","shorter limits render first",...(phone?["touch activation","44px tab targets"]:["drag-and-drop and keyboard reorder","no layout shift"]),
        "toolbar percentages update with provider selection","four provider tabs fit without scrolling","percentage tab labels","OpenCode OAuth switch and quota refresh","Antigravity used quota and disclosures","Antigravity icon-only display, cached percentage and recovery","exact Copilot credits","allowance setting",
        "shared settings control geometry and interaction","Status drawer",
        "unknown allowance and observed zero","no horizontal page overflow"]});
    await context.close();
  }
} finally { await browser.close(); }
writeFileSync(path.join(output,"results.json"),JSON.stringify(results,null,2)+"\n");
console.log(JSON.stringify(results,null,2));
