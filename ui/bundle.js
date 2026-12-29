// Provider Usage — kandev plugin UI bundle.
//
// Hand-written, NO-BUILD plain-JS ES module (shared host React via host.jsx —
// never bundles its own React). Registers four components:
//   • "main-top-bar" — the same toolbar on Home/Kanban, Tasks and Threads;
//     in the mobile listing menu, tap to expand an inline provider panel.
//   • "chat-top-bar" — a gauge in the session top bar that, on hover, opens a
//     panel cycling through every provider's subscription utilization. The last
//     provider selected in that panel is kept as a client-side preference.
//   • "app-status-bar-right" — an opt-in percentage, meter, or combined usage
//     display adapting to desktop/tablet status and the phone Status drawer.
//   • "plugin-settings" — configuration grouped by detected provider, with
//     shared refresh/display options and the usage connection's maintenance.
//
// All surfaces read the account-wide snapshot from the "providers" webhook.

// AUTO_REFRESH_MS is how often the UI silently re-reads the backend's warm
// snapshot so an open panel / settings card / top-bar pill keeps up with the
// server-side poller (which refreshes every provider, Augment included). The
// re-read hits the cached snapshot (no `refresh=1`), so it's cheap.
var AUTO_REFRESH_MS = 60 * 1000;
var DISCOVERY_RETRY_MS = 2 * 1000;
var TOPBAR_STYLE_ID = "kandev-provider-usage-topbar-style";
var TRANSLATIONS = {
  en: {
    providerUsage: "Provider usage",
    pluginSettings: "Plugin settings",
    codexCreditsRemaining: "Credits remaining",
    accountBalance: "Balance", balanceEmpty: "No balance left", balanceUnusable: "Unusable",
    geminiQuotaUnavailable: "Gemini quota unavailable",
    lastReportedUsage: "Last reported usage {percentage}",
    cursorDailyUsage: "Daily Usage",
    cursorDailySpendSuffix: "spent",
    cursorDailyNotReported: "Not reported",
    cursorDailyTodayUtc: "Today · UTC",
    rescanProviders: "Rescan providers",
    loadingSettings: "Loading settings…",
  },
  "pt-pt": {
    providerUsage: "Utilização do fornecedor",
    pluginSettings: "Definições do plugin",
    codexCreditsRemaining: "Créditos restantes",
    accountBalance: "Saldo", balanceEmpty: "Sem saldo", balanceUnusable: "Inutilizável",
    geminiQuotaUnavailable: "Quota do Gemini indisponível",
    lastReportedUsage: "Última utilização reportada {percentage}",
    cursorDailyUsage: "Utilização diária",
    cursorDailySpendSuffix: "gastos",
    cursorDailyNotReported: "Não reportado",
    cursorDailyTodayUtc: "Hoje · UTC",
    rescanProviders: "Voltar a procurar fornecedores",
    loadingSettings: "A carregar definições…",
  },
  "zh-cn": {
    pluginSettings: "插件设置",
    codexCreditsRemaining: "剩余点数",
    accountBalance: "余额", balanceEmpty: "余额已用完", balanceUnusable: "不可用",
    geminiQuotaUnavailable: "Gemini 配额不可用",
    lastReportedUsage: "上次报告的用量为 {percentage}",
    rescanProviders: "重新检测提供商", loadingSettings: "正在加载设置…",
  },
  "zh-tw": {
    pluginSettings: "外掛程式設定",
    codexCreditsRemaining: "剩餘點數",
    accountBalance: "餘額", balanceEmpty: "餘額已用完", balanceUnusable: "無法使用",
    geminiQuotaUnavailable: "無法取得 Gemini 配額",
    lastReportedUsage: "上次回報的用量為 {percentage}",
    rescanProviders: "重新偵測供應商", loadingSettings: "正在載入設定…",
  },
  "zh-hk": {
    pluginSettings: "插件設定",
    codexCreditsRemaining: "剩餘點數",
    accountBalance: "餘額", balanceEmpty: "餘額已用完", balanceUnusable: "無法使用",
    geminiQuotaUnavailable: "未能取得 Gemini 配額",
    lastReportedUsage: "上次回報的用量為 {percentage}",
    rescanProviders: "重新偵測供應商", loadingSettings: "正在載入設定…",
  },
  ja: {
    pluginSettings: "プラグイン設定",
    codexCreditsRemaining: "残りクレジット",
    accountBalance: "残高", balanceEmpty: "残高なし", balanceUnusable: "利用不可",
    geminiQuotaUnavailable: "Gemini の使用枠を取得できません",
    lastReportedUsage: "前回報告された使用率は {percentage}",
    rescanProviders: "プロバイダーを再検出", loadingSettings: "設定を読み込み中…",
  },
  ko: {
    pluginSettings: "플러그인 설정",
    codexCreditsRemaining: "남은 크레딧",
    accountBalance: "잔액", balanceEmpty: "잔액 없음", balanceUnusable: "사용 불가",
    geminiQuotaUnavailable: "Gemini 할당량을 확인할 수 없음",
    lastReportedUsage: "마지막으로 보고된 사용량 {percentage}",
    rescanProviders: "제공업체 다시 검색", loadingSettings: "설정을 불러오는 중…",
  },
  pseudo: {
    pluginSettings: "［Þļûĝíñ šéţţíñĝš］",
    codexCreditsRemaining: "［Çŕéđíţš ŕéḿáíńíńğ］",
    accountBalance: "［Ɓåļåñçé］", balanceEmpty: "［Ñö ɓåļåñçé ļéƒţ］", balanceUnusable: "［Ûñûšåɓļé］",
    geminiQuotaUnavailable: "［Ğéɱîñî qüöţå ûñåṽåîļåɓļé］",
    lastReportedUsage: "［Ļåšţ řéþöřţéð ûšåĝé {percentage}］",
    rescanProviders: "［Řéšçåñ þřöṽîðéřš］", loadingSettings: "［Ļöåðîñĝ šéţţîñĝš…］",
  },
};
var TOPBAR_CSS =
  "#provider-usage-topbar[data-provider-usage-legacy=true]{height:28px;min-height:28px}" +
  "#provider-usage-topbar[data-provider-usage-legacy=true][data-provider-usage-mode=icon]{width:28px}" +
  "@media (max-width:639px){#provider-usage-topbar[data-provider-usage-legacy=true]{height:44px;min-height:44px}" +
  "#provider-usage-topbar[data-provider-usage-legacy=true][data-provider-usage-mode=icon]{width:44px}}" +
  ".provider-usage-menu [data-provider-usage-panel] button{min-height:44px!important;min-width:44px!important}" +
  ".provider-usage-menu [data-provider-usage-panel] button.provider-usage-refresh{min-height:20px!important;min-width:0!important}" +
  "button.provider-usage-refresh{min-height:20px;padding:1px 6px;line-height:1.2}" +
  "@media (max-width:639px),(pointer:coarse){.provider-usage-menu [data-provider-usage-panel] button.provider-usage-refresh,button.provider-usage-refresh{min-height:28px!important;min-width:44px!important}}" +
  ".provider-quota-summary{cursor:pointer;border-radius:4px}" +
  ".provider-quota-summary:focus-visible{outline:2px solid var(--ring);outline-offset:2px}" +
  "@media (max-width:639px),(pointer:coarse){.provider-quota-summary{min-height:44px;align-content:center}}" +
  // Match the host utility layer so its important square-button rules can be overridden.
  "@layer utilities{.provider-usage-menu #provider-usage-topbar[data-provider-usage-legacy=true]{width:auto!important;padding:0 8px!important;align-self:flex-start}" +
  ".provider-usage-menu #provider-usage-topbar[data-provider-usage-legacy=true][data-provider-usage-mode=pill]{min-width:72px!important}}";
var RESET_CREDITS_CSS =
  ".provider-reset-credits summary{list-style:none;cursor:pointer;border-radius:4px}" +
  ".provider-reset-credits summary::-webkit-details-marker{display:none}" +
  ".provider-reset-credits summary:hover{background:var(--muted)}" +
  ".provider-reset-credits summary:focus-visible{outline:2px solid var(--ring);outline-offset:3px}" +
  ".provider-reset-credits .provider-reset-chevron{transition:transform 150ms ease-out}" +
  ".provider-reset-credits details[open] .provider-reset-chevron{transform:rotate(180deg)}" +
  "@media (prefers-reduced-motion:reduce){.provider-reset-credits .provider-reset-chevron{transition:none}}";
var PROVIDER_TABS_CSS =
  ".provider-usage-tabs{position:relative;display:flex;flex-wrap:wrap;align-items:center;gap:3px;padding:2px 0 8px;border-bottom:1px solid var(--border)}" +
  ".provider-usage-tabs button{flex:none;cursor:default}" +
  ".provider-usage-tabs button[data-dragging=true]{opacity:.45}" +
  ".provider-usage-tabs button[data-drop-target=true]{outline:2px dashed var(--ring,var(--foreground));outline-offset:-2px}" +
  ".provider-usage-tabs button:focus-visible{outline:2px solid var(--ring,var(--foreground));outline-offset:-2px}";

function injectTopbarStyles() {
  if (typeof document === "undefined" || document.getElementById(TOPBAR_STYLE_ID)) return;
  var style = document.createElement("style");
  style.id = TOPBAR_STYLE_ID;
  style.textContent = TOPBAR_CSS + RESET_CREDITS_CSS + PROVIDER_TABS_CSS;
  document.head.appendChild(style);
}

function usePluginTranslation(host) {
  if (!host.i18n || typeof host.i18n.useTranslation !== "function") return null;
  return host.i18n.useTranslation();
}

function translatedText(translation, key, fallback) {
  if (fallback === undefined) fallback = TRANSLATIONS.en[key];
  if (!translation || typeof translation.t !== "function") return fallback;
  var value = translation.t(key, { defaultValue: fallback });
  return typeof value === "string" && value ? value : fallback;
}

function removeTopbarStyles() {
  if (typeof document === "undefined") return;
  var style = document.getElementById(TOPBAR_STYLE_ID);
  if (style && style.parentNode) style.parentNode.removeChild(style);
}

function statusRefreshDelay(data) {
  return data ? AUTO_REFRESH_MS : DISCOVERY_RETRY_MS;
}

// ---- palette --------------------------------------------------------------
// Calm by default: normal usage is a soft indigo (not green), and only genuinely
// high usage warms to amber / muted coral (never a hard red). Text stays neutral
// so the panel reads calm — the bar fill carries the signal.
// The host's own classes for warning text, as its Action uses.
var WARN_TEXT_CLASS = "text-amber-600 dark:text-amber-400";
var COLOR = {
  base: "#8085e6", // normal — soft indigo
  long: "#1f9e8f", // normal, for the longer of two limits in the top-bar rings
  untimed: "#8a8f9c", // normal, for a ring whose limit has no known time window
  warn: "#e0a95e", // >= warn — soft amber
  high: "#d97b6c", // >= high — muted coral (not red)
  problem: "color-mix(in srgb,#d97b6c 60%,var(--foreground))", // coral as small text, readable in both themes
  accent: "#7c82e8", // UI accents (active tab)
  accentBg: "rgba(124,130,232,0.13)",
  track: "rgba(130,140,160,0.16)",
};

// Status display is independent from the always-available session top-bar UI.
// Unknown and missing values stay off so upgrades never add global chrome.
function statusBarMode(value) {
  var normalized = String(value || "").trim().toLowerCase();
  return normalized === "percentage" || normalized === "meter" || normalized === "both" ? normalized : "off";
}

// The top bar keeps its single highest percentage for unknown and missing values.
function topBarParts(value) {
  return {
    rings: value === "rings" || value === "both",
    percentages: value === "percentages" || value === "both",
  };
}

function statusBarParts(value) {
  var mode = statusBarMode(value);
  return {
    meter: mode === "meter" || mode === "both",
    percentage: mode === "percentage" || mode === "both",
  };
}

var PROVIDER_LABELS = {
  omp: "omp",
  claude: "Claude",
  codex: "Codex / OpenAI",
  gemini: "Gemini",
  antigravity: "Antigravity",
  copilot: "GitHub Copilot",
  cursor: "Cursor",
  devin: "Devin",
  grok: "Grok",
  opencodego: "OpenCode",
  amp: "Amp",
  augment: "Augment",
  mistral: "Mistral",
};

function providerLabel(id) {
  if (PROVIDER_LABELS[id]) return PROVIDER_LABELS[id];
  var s = String(id || "provider");
  return s.charAt(0).toUpperCase() + s.slice(1);
}

// Monogram fallback only — used for a provider with no real brand mark in
// PROVIDER_SVG below. A small rounded square in a brand-ish hue.
var PROVIDER_ICON = {
  claude: { mono: "Cl", bg: "#d97757" },
  codex: { mono: "Cx", bg: "#10a37f" },
  gemini: { mono: "Ge", bg: "#4285f4" },
  antigravity: { mono: "Ag", bg: "#60ba7e" },
  grok: { mono: "Gk", bg: "#1f2937" },
  copilot: { mono: "Co", bg: "#6e5494" },
  cursor: { mono: "Cu", bg: "#111827" },
  devin: { mono: "Dv", bg: "#3765e6" },
  augment: { mono: "Au", bg: "#6152d9" },
  mistral: { mono: "Mv", bg: "#fa500f" },
  amp: { mono: "Am", bg: "#8b5cf6" },
  deepinfra: { mono: "Di", bg: "#64748b" },
};

function providerIconSpec(id) {
  if (PROVIDER_ICON[id]) return PROVIDER_ICON[id];
  var s = providerShort(id);
  return { mono: (s.slice(0, 2) || "?").replace(/^./, function (c) { return c.toUpperCase(); }), bg: "#64748b" };
}

// besideBalance lets the letters widen the icon when a browser enforces a larger
// minimum font size, so they do not cover the amount.
function providerMonoIcon(h, id, size, accessibleLabel, besideBalance) {
  var spec = providerIconSpec(id);
  var s = size || 15;
  return h(
    "span",
    {
      role: accessibleLabel ? "img" : undefined,
      "aria-label": accessibleLabel || undefined,
      "aria-hidden": accessibleLabel ? undefined : "true",
      style: {
        display: "inline-flex",
        alignItems: "center",
        justifyContent: "center",
        [besideBalance ? "minWidth" : "width"]: s + "px",
        height: s + "px",
        borderRadius: "4px",
        background: spec.bg,
        color: "#fff",
        fontSize: Math.round(s * 0.52) + "px",
        fontWeight: 700,
        lineHeight: 1,
        letterSpacing: "-0.02em",
        flex: "0 0 auto",
      },
    },
    spec.mono,
  );
}

// Real brand marks, monochrome (currentColor) for a sober greyscale look. Marks
// stay at full foreground brightness while adjacent labels carry muted/active
// emphasis. Each entry is { vb, inner } (source viewBox + inner SVG).
var PROVIDER_SVG = {"deepseek":{"vb":"3.5 5.5 24.8 20","inner":"<path d=\"M27.501 8.46875C27.249 8.3457 27.1406 8.58008 26.9932 8.69922C26.9434 8.73828 26.9004 8.78906 26.8584 8.83398C26.4902 9.22852 26.0605 9.48633 25.5 9.45508C24.6787 9.41016 23.9785 9.66797 23.3594 10.2969C23.2275 9.52148 22.79 9.05859 22.125 8.76172C21.7764 8.60742 21.4238 8.45312 21.1807 8.11719C21.0098 7.87891 20.9639 7.61328 20.8779 7.35156C20.8242 7.19336 20.7695 7.03125 20.5879 7.00391C20.3906 6.97266 20.3135 7.13867 20.2363 7.27734C19.9258 7.84375 19.8066 8.46875 19.8174 9.10156C19.8447 10.5234 20.4453 11.6562 21.6367 12.4629C21.7725 12.5547 21.8076 12.6484 21.7646 12.7832C21.6836 13.0605 21.5869 13.3301 21.501 13.6074C21.4473 13.7852 21.3662 13.8242 21.1768 13.7461C20.5225 13.4727 19.957 13.0684 19.458 12.5781C18.6104 11.7578 17.8438 10.8516 16.8877 10.1426C16.6631 9.97656 16.4395 9.82227 16.207 9.67578C15.2314 8.72656 16.335 7.94727 16.5898 7.85547C16.8574 7.75977 16.6826 7.42773 15.8193 7.43164C14.957 7.43555 14.167 7.72461 13.1611 8.10938C13.0137 8.16797 12.8594 8.21094 12.7002 8.24414C11.7871 8.07227 10.8389 8.0332 9.84766 8.14453C7.98242 8.35352 6.49219 9.23633 5.39648 10.7441C4.08105 12.5547 3.77148 14.6133 4.15039 16.7617C4.54883 19.0234 5.70215 20.8984 7.47559 22.3633C9.31348 23.8809 11.4307 24.625 13.8457 24.4824C15.3125 24.3984 16.9463 24.2012 18.7881 22.6406C19.2529 22.8711 19.7402 22.9629 20.5498 23.0332C21.1729 23.0918 21.7725 23.002 22.2373 22.9062C22.9648 22.752 22.9141 22.0781 22.6514 21.9531C20.5186 20.959 20.9863 21.3633 20.5605 21.0371C21.6445 19.752 23.2783 18.418 23.917 14.0977C23.9668 13.7539 23.9238 13.5391 23.917 13.2598C23.9131 13.0918 23.9512 13.0254 24.1445 13.0059C24.6787 12.9453 25.1973 12.7988 25.6738 12.5352C27.0557 11.7793 27.6123 10.5391 27.7441 9.05078C27.7637 8.82422 27.7402 8.58789 27.501 8.46875ZM15.46 21.8613C13.3926 20.2344 12.3906 19.6992 11.9766 19.7227C11.5898 19.7441 11.6592 20.1875 11.7441 20.4766C11.833 20.7617 11.9492 20.959 12.1123 21.209C12.2246 21.375 12.3018 21.623 12 21.8066C11.334 22.2207 10.1768 21.668 10.1221 21.6406C8.77539 20.8477 7.64941 19.7988 6.85547 18.3652C6.08984 16.9844 5.64453 15.5039 5.57129 13.9238C5.55176 13.541 5.66406 13.4062 6.04297 13.3379C6.54199 13.2461 7.05762 13.2266 7.55664 13.2988C9.66602 13.6074 11.4619 14.5527 12.9668 16.0469C13.8262 16.9004 14.4766 17.918 15.1465 18.9121C15.8584 19.9688 16.625 20.9746 17.6006 21.7988C17.9443 22.0879 18.2197 22.3086 18.4824 22.4707C17.6895 22.5586 16.3652 22.5781 15.46 21.8613ZM16.4502 15.4805C16.4502 15.3105 16.5859 15.1758 16.7568 15.1758C16.7949 15.1758 16.8301 15.1836 16.8613 15.1953C16.9033 15.2109 16.9424 15.2344 16.9727 15.2695C17.0273 15.3223 17.0586 15.4004 17.0586 15.4805C17.0586 15.6504 16.9229 15.7852 16.7529 15.7852C16.582 15.7852 16.4502 15.6504 16.4502 15.4805ZM19.5273 17.0625C19.3301 17.1426 19.1328 17.2129 18.9434 17.2207C18.6494 17.2344 18.3281 17.1152 18.1533 16.9688C17.8828 16.7422 17.6895 16.6152 17.6074 16.2168C17.5732 16.0469 17.5928 15.7852 17.623 15.6348C17.6934 15.3105 17.6152 15.1035 17.3877 14.9141C17.2012 14.7598 16.9658 14.7188 16.7061 14.7188C16.6094 14.7188 16.5205 14.6758 16.4541 14.6406C16.3457 14.5859 16.2568 14.4512 16.3418 14.2852C16.3691 14.2324 16.501 14.1016 16.5322 14.0781C16.8838 13.877 17.29 13.9434 17.666 14.0938C18.0146 14.2363 18.2773 14.498 18.6562 14.8672C19.0439 15.3145 19.1133 15.4395 19.334 15.7734C19.5078 16.0371 19.667 16.3066 19.7754 16.6152C19.8408 16.8066 19.7559 16.9648 19.5273 17.0625Z\"></path>"},"claude":{"vb":"0 0 24 24","inner":"<path d=\"M4.709 15.955l4.72-2.647.08-.23-.08-.128H9.2l-.79-.048-2.698-.073-2.339-.097-2.266-.122-.571-.121L0 11.784l.055-.352.48-.321.686.06 1.52.103 2.278.158 1.652.097 2.449.255h.389l.055-.157-.134-.098-.103-.097-2.358-1.596-2.552-1.688-1.336-.972-.724-.491-.364-.462-.158-1.008.656-.722.881.06.225.061.893.686 1.908 1.476 2.491 1.833.365.304.145-.103.019-.073-.164-.274-1.355-2.446-1.446-2.49-.644-1.032-.17-.619a2.97 2.97 0 01-.104-.729L6.283.134 6.696 0l.996.134.42.364.62 1.414 1.002 2.229 1.555 3.03.456.898.243.832.091.255h.158V9.01l.128-1.706.237-2.095.23-2.695.08-.76.376-.91.747-.492.584.28.48.685-.067.444-.286 1.851-.559 2.903-.364 1.942h.212l.243-.242.985-1.306 1.652-2.064.73-.82.85-.904.547-.431h1.033l.76 1.129-.34 1.166-1.064 1.347-.881 1.142-1.264 1.7-.79 1.36.073.11.188-.02 2.856-.606 1.543-.28 1.841-.315.833.388.091.395-.328.807-1.969.486-2.309.462-3.439.813-.042.03.049.061 1.549.146.662.036h1.622l3.02.225.79.522.474.638-.079.485-1.215.62-1.64-.389-3.829-.91-1.312-.329h-.182v.11l1.093 1.068 2.006 1.81 2.509 2.33.127.578-.322.455-.34-.049-2.205-1.657-.851-.747-1.926-1.62h-.128v.17l.444.649 2.345 3.521.122 1.08-.17.353-.608.213-.668-.122-1.374-1.925-1.415-2.167-1.143-1.943-.14.08-.674 7.254-.316.37-.729.28-.607-.461-.322-.747.322-1.476.389-1.924.315-1.53.286-1.9.17-.632-.012-.042-.14.018-1.434 1.967-2.18 2.945-1.726 1.845-.414.164-.717-.37.067-.662.401-.589 2.388-3.036 1.44-1.882.93-1.086-.006-.158h-.055L4.132 18.56l-1.13.146-.487-.456.061-.746.231-.243 1.908-1.312-.006.006z\"></path>"},"codex":{"vb":"0 0 24 24","inner":"<path d=\"M9.205 8.658v-2.26c0-.19.072-.333.238-.428l4.543-2.616c.619-.357 1.356-.523 2.117-.523 2.854 0 4.662 2.212 4.662 4.566 0 .167 0 .357-.024.547l-4.71-2.759a.797.797 0 00-.856 0l-5.97 3.473zm10.609 8.8V12.06c0-.333-.143-.57-.429-.737l-5.97-3.473 1.95-1.118a.433.433 0 01.476 0l4.543 2.617c1.309.76 2.189 2.378 2.189 3.948 0 1.808-1.07 3.473-2.76 4.163zM7.802 12.703l-1.95-1.142c-.167-.095-.239-.238-.239-.428V5.899c0-2.545 1.95-4.472 4.591-4.472 1 0 1.927.333 2.712.928L8.23 5.067c-.285.166-.428.404-.428.737v6.898zM12 15.128l-2.795-1.57v-3.33L12 8.658l2.795 1.57v3.33L12 15.128zm1.796 7.23c-1 0-1.927-.332-2.712-.927l4.686-2.712c.285-.166.428-.404.428-.737v-6.898l1.974 1.142c.167.095.238.238.238.428v5.233c0 2.545-1.974 4.472-4.614 4.472zm-5.637-5.303l-4.544-2.617c-1.308-.761-2.188-2.378-2.188-3.948A4.482 4.482 0 014.21 6.327v5.423c0 .333.143.571.428.738l5.947 3.449-1.95 1.118a.432.432 0 01-.476 0zm-.262 3.9c-2.688 0-4.662-2.021-4.662-4.519 0-.19.024-.38.047-.57l4.686 2.71c.286.167.571.167.856 0l5.97-3.448v2.26c0 .19-.07.333-.237.428l-4.543 2.616c-.619.357-1.356.523-2.117.523zm5.899 2.83a5.947 5.947 0 005.827-4.756C22.287 18.339 24 15.84 24 13.296c0-1.665-.713-3.282-1.998-4.448.119-.5.19-.999.19-1.498 0-3.401-2.759-5.947-5.946-5.947-.642 0-1.26.095-1.88.31A5.962 5.962 0 0010.205 0a5.947 5.947 0 00-5.827 4.757C1.713 5.447 0 7.945 0 10.49c0 1.666.713 3.283 1.998 4.448-.119.5-.19 1-.19 1.499 0 3.401 2.759 5.946 5.946 5.946.642 0 1.26-.095 1.88-.309a5.96 5.96 0 004.162 1.713z\"></path>"},"gemini":{"vb":"0 0 24 24","inner":"<path d=\"M20.616 10.835a14.147 14.147 0 01-4.45-3.001 14.111 14.111 0 01-3.678-6.452.503.503 0 00-.975 0 14.134 14.134 0 01-3.679 6.452 14.155 14.155 0 01-4.45 3.001c-.65.28-1.318.505-2.002.678a.502.502 0 000 .975c.684.172 1.35.397 2.002.677a14.147 14.147 0 014.45 3.001 14.112 14.112 0 013.679 6.453.502.502 0 00.975 0c.172-.685.397-1.351.677-2.003a14.145 14.145 0 013.001-4.45 14.113 14.113 0 016.453-3.678.503.503 0 000-.975 13.245 13.245 0 01-2.003-.678z\"></path>"},"copilot":{"vb":"0 0 24 24","inner":"<path fill-rule=\"evenodd\" d=\"M19.245 5.364c1.322 1.36 1.877 3.216 2.11 5.817.622 0 1.2.135 1.592.654l.73.964c.21.278.323.61.323.955v2.62c0 .339-.173.669-.453.868C20.239 19.602 16.157 21.5 12 21.5c-4.6 0-9.205-2.583-11.547-4.258-.28-.2-.452-.53-.453-.868v-2.62c0-.345.113-.679.321-.956l.73-.963c.392-.517.974-.654 1.593-.654l.029-.297c.25-2.446.81-4.213 2.082-5.52 2.461-2.54 5.71-2.851 7.146-2.864h.198c1.436.013 4.685.323 7.146 2.864zm-7.244 4.328c-.284 0-.613.016-.962.05-.123.447-.305.85-.57 1.108-1.05 1.023-2.316 1.18-2.994 1.18-.638 0-1.306-.13-1.851-.464-.516.165-1.012.403-1.044.996a65.882 65.882 0 00-.063 2.884l-.002.48c-.002.563-.005 1.126-.013 1.69.002.326.204.63.51.765 2.482 1.102 4.83 1.657 6.99 1.657 2.156 0 4.504-.555 6.985-1.657a.854.854 0 00.51-.766c.03-1.682.006-3.372-.076-5.053-.031-.596-.528-.83-1.046-.996-.546.333-1.212.464-1.85.464-.677 0-1.942-.157-2.993-1.18-.266-.258-.447-.661-.57-1.108-.32-.032-.64-.049-.96-.05zm-2.525 4.013c.539 0 .976.426.976.95v1.753c0 .525-.437.95-.976.95a.964.964 0 01-.976-.95v-1.752c0-.525.437-.951.976-.951zm5 0c.539 0 .976.426.976.95v1.753c0 .525-.437.95-.976.95a.964.964 0 01-.976-.95v-1.752c0-.525.437-.951.976-.951zM7.635 5.087c-1.05.102-1.935.438-2.385.906-.975 1.037-.765 3.668-.21 4.224.405.394 1.17.657 1.995.657h.09c.649-.013 1.785-.176 2.73-1.11.435-.41.705-1.433.675-2.47-.03-.834-.27-1.52-.63-1.813-.39-.336-1.275-.482-2.265-.394zm6.465.394c-.36.292-.6.98-.63 1.813-.03 1.037.24 2.06.675 2.47.968.957 2.136 1.104 2.776 1.11h.044c.825 0 1.59-.263 1.995-.657.555-.556.765-3.187-.21-4.224-.45-.468-1.335-.804-2.385-.906-.99-.088-1.875.058-2.265.394zM12 7.615c-.24 0-.525.015-.84.044.03.16.045.336.06.526l-.001.159a2.94 2.94 0 01-.014.25c.225-.022.425-.027.612-.028h.366c.187 0 .387.006.612.028-.015-.146-.015-.277-.015-.409.015-.19.03-.365.06-.526a9.29 9.29 0 00-.84-.044z\"></path>"},"amp":{"vb":"0 0 24 24","inner":"<path d=\"M15.087 23.18L12.03 24l-2.097-7.823-5.738 5.738-2.251-2.251 5.718-5.719-7.769-2.082.82-3.057 11.294 3.08 3.08 11.295z\"></path><path d=\"M19.505 18.762l-3.057.82-2.564-9.573-9.572-2.564.819-3.057 11.295 3.079 3.08 11.295z\"></path><path d=\"M23.893 14.374l-3.057.82-2.565-9.572L8.7 3.057 9.52 0l11.295 3.08 3.079 11.294z\"></path>"},"cursor":{"vb":"0 0 24 24","inner":"<path d=\"M22.106 5.68L12.5.135a.998.998 0 00-.998 0L1.893 5.68a.84.84 0 00-.419.726v11.186c0 .3.16.577.42.727l9.607 5.547a.999.999 0 00.998 0l9.608-5.547a.84.84 0 00.42-.727V6.407a.84.84 0 00-.42-.726zm-.603 1.176L12.228 22.92c-.063.108-.228.064-.228-.061V12.34a.59.59 0 00-.295-.51l-9.11-5.26c-.107-.062-.063-.228.062-.228h18.55c.264 0 .428.286.296.514z\"></path>"},"grok":{"vb":"0 0 24 24","inner":"<path d=\"M9.27 15.29l7.978-5.897c.391-.29.95-.177 1.137.272.98 2.369.542 5.215-1.41 7.169-1.951 1.954-4.667 2.382-7.149 1.406l-2.711 1.257c3.889 2.661 8.611 2.003 11.562-.953 2.341-2.344 3.066-5.539 2.388-8.42l.006.007c-.983-4.232.242-5.924 2.75-9.383.06-.082.12-.164.179-.248l-3.301 3.305v-.01L9.267 15.292M7.623 16.723c-2.792-2.67-2.31-6.801.071-9.184 1.761-1.763 4.647-2.483 7.166-1.425l2.705-1.25a7.808 7.808 0 00-1.829-1A8.975 8.975 0 005.984 5.83c-2.533 2.536-3.33 6.436-1.962 9.764 1.022 2.487-.653 4.246-2.34 6.022-.599.63-1.199 1.259-1.682 1.925l7.62-6.815\"></path>"},"opencode":{"vb":"0 0 24 24","inner":"<path d=\"M16 6H8v12h8V6zm4 16H4V2h16v20z\"></path>"},"opencodego":{"vb":"0 0 24 30","inner":"<path fill-rule=\"evenodd\" d=\"M0 0h24v30H0V0zm6 12h12v12H6V12z\"></path>"},"augment":{"vb":"0 0 512 512","inner":"<path d=\"M78.844 464.762c-8.453 0-15.573-1.451-21.359-4.339-5.77-2.888-10.144-7.289-13.076-13.095-2.932-5.807-4.436-12.912-4.436-21.255v-86.028c0-10.605-2.125-18.321-6.329-23.135-4.234-4.798-11.742-7.334-22.507-7.579-3.35 0-6.034-1.253-8.066-3.804C1.008 303.005 0 300.087 0 296.832c0-3.53 1.008-6.448 3.071-8.725 2.048-2.277 4.762-3.53 8.066-3.774 10.765-.26 18.273-2.781 22.507-7.579 4.235-4.798 6.329-12.392 6.329-22.752v-86.028c0-12.637 3.35-22.249 10.005-28.804 6.654-6.555 16.287-9.856 28.866-9.856H181.5c3.862 0 7.042 1.146 9.617 3.408 2.559 2.277 3.862 5.195 3.862 8.694 0 3.301-1.086 6.128-3.257 8.542-2.172 2.414-5.057 3.622-8.671 3.622H87.732c-5.413 0-9.508 1.39-12.316 4.171-2.823 2.781-4.234 7.075-4.234 12.912v86.425c0 7.579-1.551 14.455-4.623 20.644-3.07 6.204-7.181 11.063-12.316 14.623-5.134 3.53-11.137 5.302-18.07 5.302v-1.528c6.933 0 12.936 1.773 18.07 5.303 5.135 3.529 9.245 8.404 12.316 14.623 3.072 6.188 4.623 13.064 4.623 20.643v86.808c0 5.837 1.411 10.115 4.234 12.911 2.823 2.812 6.934 4.172 12.316 4.172h95.318c3.583 0 6.468 1.207 8.671 3.606 2.202 2.414 3.257 5.257 3.257 8.542s-1.272 6.097-3.862 8.511c-2.575 2.414-5.771 3.606-9.617 3.606H78.844v-.092ZM330.501 464.768c-3.862 0-7.042-1.207-9.617-3.606-2.575-2.414-3.863-5.256-3.863-8.511 0-3.255 1.086-6.128 3.258-8.542 2.171-2.414 5.057-3.606 8.671-3.606h95.317c5.414 0 9.509-1.36 12.316-4.171 2.823-2.781 4.235-7.075 4.235-12.912v-86.808c0-7.579 1.551-14.455 4.622-20.643 3.071-6.204 7.182-11.063 12.316-14.623 5.134-3.53 11.137-5.303 18.071-5.303v1.528c-6.934 0-12.937-1.772-18.071-5.302-5.134-3.53-9.245-8.404-12.316-14.623-3.071-6.189-4.622-13.065-4.622-20.644v-86.425c0-5.807-1.412-10.1-4.235-12.912-2.823-2.781-6.933-4.171-12.316-4.171H328.95c-3.583 0-6.469-1.208-8.671-3.622-2.172-2.384-3.258-5.241-3.258-8.542 0-3.529 1.272-6.417 3.863-8.694 2.559-2.277 5.755-3.407 9.617-3.407h102.654c12.58 0 22.181 3.3 28.867 9.855 6.685 6.556 10.005 16.167 10.005 28.804v86.028c0 10.36 2.125 17.969 6.328 22.752 4.235 4.798 11.742 7.334 22.507 7.579 3.351.244 6.034 1.497 8.066 3.774 2.063 2.277 3.071 5.195 3.071 8.725 0 3.301-1.008 6.189-3.071 8.695-2.032 2.521-4.762 3.804-8.066 3.804-10.765.245-18.257 2.781-22.507 7.579-4.234 4.798-6.328 12.5-6.328 23.135v86.028c0 8.358-1.474 15.418-4.437 21.255-2.962 5.837-7.305 10.176-13.076 13.095-5.785 2.888-12.905 4.339-21.359 4.339H330.501v.092Z\"></path><path d=\"M356.885 329.738c18.691 0 33.846-14.929 33.846-33.342 0-18.412-15.155-33.341-33.846-33.341-18.691 0-33.846 14.929-33.846 33.341 0 18.413 15.155 33.342 33.846 33.342ZM167.305 329.738c18.691 0 33.846-14.929 33.846-33.342 0-18.412-15.155-33.341-33.846-33.341-18.691 0-33.846 14.929-33.846 33.341 0 18.413 15.155 33.342 33.846 33.342ZM244.477 32.846l-2.59 68.135c0 3.82-3.661 5.73-10.983 5.73-7.321 0-10.982-1.91-10.982-5.73-.651-16.976-1.178-30.148-1.613-39.484-.217-9.55-.434-16.35-.651-20.384-.217-4.034-.326-6.479-.326-7.32v-1.268c0-4.874 4.529-7.319 13.572-7.319 9.044 0 13.573 2.552 13.573 7.64Zm54.941 0-2.59 68.135c0 3.82-3.661 5.73-10.982 5.73-7.322 0-10.982-1.91-10.982-5.73-.652-16.976-1.179-30.148-1.613-39.484-.218-9.55-.435-16.35-.652-20.384-.217-4.034-.326-6.479-.326-7.32v-1.268c0-4.874 4.53-7.319 13.573-7.319s13.572 2.552 13.572 7.64Z\"></path>"},"antigravity":{"vb":"0 0 100 100","inner":"<path d=\"M85.2843 88.0301C90.1329 91.6664 97.4057 89.2422 90.7389 82.5755C70.7389 63.1816 74.9813 9.84827 50.1329 9.84827C25.2843 9.84827 29.5267 63.1816 9.52673 82.5755C2.25402 89.8483 10.1328 91.6664 14.9813 88.0301C33.7692 75.3028 32.5571 52.8786 50.1329 52.8786C67.7086 52.8786 66.4965 75.3028 85.2843 88.0301Z\"></path>"}}; /* __BRAND_ICONS__ */

// Kandev's own omp agent logo, which keeps its orange accent in both themes.
PROVIDER_SVG.omp = {
  vb: "0 0 120 90",
  inner:
    '<rect x="10" y="8" width="100" height="12" rx="2"/>' +
    '<rect x="25" y="20" width="12" height="62" rx="2"/>' +
    '<rect x="75" y="20" width="12" height="45" rx="2"/>' +
    '<rect x="71" y="55" width="20" height="16" rx="3" fill="#f97316"/>' +
    '<g style="fill:var(--background)"><rect x="76" y="59" width="3" height="8" rx="1"/><rect x="82" y="59" width="3" height="8" rx="1"/></g>' +
    '<g fill="#f97316" opacity="0.8"><circle cx="18" cy="14" r="2"/><circle cx="102" cy="14" r="2"/></g>',
};

// providerIcon renders the real brand mark when known, else the monogram chip.
function providerIcon(h, id, size, accessibleLabel, besideBalance) {
  var brand = PROVIDER_SVG[id];
  if (!brand) return providerMonoIcon(h, id, size, accessibleLabel, besideBalance);
  var s = size || 15;
  return h("svg", {
    xmlns: "http://www.w3.org/2000/svg",
    width: s,
    height: s,
    viewBox: brand.vb || "0 0 24 24",
    fill: "currentColor",
    role: accessibleLabel ? "img" : undefined,
    "aria-label": accessibleLabel || undefined,
    "aria-hidden": accessibleLabel ? undefined : "true",
    // Host buttons size icons with a class, which only an inline size overrides.
    style: { width: s + "px", height: s + "px", flex: "0 0 auto", color: "var(--foreground)", opacity: 1 },
    dangerouslySetInnerHTML: { __html: brand.inner },
  });
}

// tierColor maps a utilization percentage to a bar colour using backend
// thresholds — soft indigo normally, warming only when high.
function tierColor(pct, warn, high, base) {
  var w = typeof warn === "number" ? warn : 75;
  var hi = typeof high === "number" ? high : 90;
  if (pct >= hi) return COLOR.high;
  if (pct >= w) return COLOR.warn;
  return base || COLOR.base;
}

function fmtPct(n) {
  var v = typeof n === "number" && isFinite(n) ? n : 0;
  return (v >= 10 || v === 0 ? Math.round(v) : v.toFixed(1)) + "%";
}

// fmtReset renders a compact relative countdown from reset_at (fallback: the
// provider's own reset string, de-run-together).
function fmtReset(w) {
  var verb = w.reset_verb || "resets";
  if (w.reset_at) {
    var ms = new Date(w.reset_at).getTime() - Date.now();
    if (isFinite(ms)) {
      if (ms <= 0) return verb + " now";
      var mins = Math.floor(ms / 60000);
      var days = Math.floor(mins / 1440);
      var hours = Math.floor((mins % 1440) / 60);
      var rem = mins % 60;
      if (days > 0) return verb + " in " + days + "d " + hours + "h";
      if (hours > 0) return verb + " in " + hours + "h " + rem + "m";
      return verb + " in " + rem + "m";
    }
  }
  if (w.reset_description) return String(w.reset_description).replace(/([a-z])([A-Z0-9])/g, "$1 $2").trim();
  return "";
}

function antigravityLimitReported(limit) {
  return !limit.usage_unknown && Number.isFinite(limit.utilization_pct);
}

function antigravityGeminiMissing(groups) {
  return Boolean(groups && groups.some(function (group) { return group.label === "Claude + GPT"; }) &&
    !groups.some(function (group) {
      return /^Gemini\b/i.test(group.label) && group.limits.some(antigravityLimitReported);
    }));
}

function antigravityLastReportedPercent(usage) {
  var last = usage.antigravity_last_reported;
  if (!last || !Number.isFinite(last.utilization_pct) || (last.reset_at && Date.parse(last.reset_at) <= Date.now())) return;
  return fmtPct(Math.max(0, Math.min(100, last.utilization_pct)));
}

function antigravityPartialDescription(translation, lastReported) {
  var unavailable = translatedText(translation, "geminiQuotaUnavailable");
  if (!lastReported) return unavailable;
  return unavailable + " · " + translatedText(translation, "lastReportedUsage").replace("{percentage}", lastReported);
}

// Sort every provider's quota windows shortest first (5-hour, daily, weekly,
// monthly). Use the source duration when available and fall back to familiar
// labels for older snapshots. Unknown durations keep their source order.
function windowDurationSeconds(w) {
  if (!w) return Infinity;
  if (typeof w.window_seconds === "number" && isFinite(w.window_seconds) && w.window_seconds > 0) return w.window_seconds;
  var label = String(w.account_label || w.label || w.name || "").toLowerCase();
  if (!label) return Infinity;
  var match = label.match(/(\d+(?:\.\d+)?)\s*[- ]?\s*(months?|month|minutes?|mins?|min|hours?|hrs?|hour|hr|days?|day|weeks?|week|mo|h|d|w)\b/);
  if (match) {
    var amount = parseFloat(match[1]);
    var unit = match[2];
    var unitSeconds = null;
    if (/^mo/.test(unit)) unitSeconds = 30 * 86400;
    else if (/^min/.test(unit)) unitSeconds = 60;
    else if (/^h/.test(unit)) unitSeconds = 3600;
    else if (/^d/.test(unit)) unitSeconds = 86400;
    else if (/^w/.test(unit)) unitSeconds = 7 * 86400;
    if (unitSeconds && amount > 0) return amount * unitSeconds;
  }
  if (/\bannual\b|\byearly\b/.test(label)) return 365 * 86400;
  if (/\bmonthly\b/.test(label)) return 30 * 86400;
  if (/\bweekly\b/.test(label)) return 7 * 86400;
  if (/\bdaily\b/.test(label)) return 86400;
  return Infinity;
}

function sortUsageWindows(windows) {
  return (windows || []).map(function (window, index) {
    return { window: window, index: index, duration: windowDurationSeconds(window) };
  }).sort(function (a, b) {
    if (a.duration < b.duration) return -1;
    if (a.duration > b.duration) return 1;
    return a.index - b.index;
  }).map(function (entry) { return entry.window; });
}

function usageDisplayWindows(usage) {
  if (usage && usage.antigravity_quota_groups) {
    return sortUsageWindows(usage.antigravity_quota_groups.flatMap(function (group) {
      return group.limits.filter(antigravityLimitReported).map(function (limit) {
        var label = group.label + (limit.label === "Reported limit" ? "" : " " + limit.label.toLowerCase());
        return Object.assign({}, limit, { label: label, quota_group: group.label, source_limit: limit });
      });
    }));
  }
  var windows = (usage && usage.windows) || [];
  if (windows.length) return sortUsageWindows(windows);
  var credits = usage && usage.provider === "copilot" && usage.copilot_credits;
  if (!credits || typeof credits.used !== "number" || !isFinite(credits.used) || credits.used < 0 ||
      typeof credits.allowance !== "number" || !isFinite(credits.allowance) || credits.allowance <= 0) return windows;
  return [{ label: "AI credits", utilization_pct: credits.used / credits.allowance * 100, scoped: true,
    reset_at: credits.reset_at, reset_description: credits.reset_description, display_allowance: true }];
}

// The server sends a balance only when balances are displayed as amounts, and
// omits the windows it replaces.
function balanceDetail(balance, translation) {
  var problem = balance.status === "available" ? "" :
    translatedText(translation, balance.status === "empty" ? "balanceEmpty" : "balanceUnusable");
  var label = translatedText(translation, "accountBalance");
  return {
    window: null, balance: balance, label: label, pct: 0, reset: "", partialDescription: "",
    problem: problem,
    compactText: balance.amount || problem,
    used: [balance.amount, problem].filter(Boolean).join(" · "),
    remaining: [balance.amount && problem, balance.note].concat((balance.rows || []).map(function (row) {
      return row.label + " " + row.value;
    })).filter(Boolean).join(" · ") || label,
  };
}

// limitsBeside lists the limits that apply together with the highest one, shortest
// first: same account or quota group, and one per duration. Limits of a single
// model or feature do not count unless the highest one is itself such a limit.
function limitsBeside(windows, highest, now) {
  if (highest.scoped) return [highest];
  var byKey = new Map();
  windows.forEach(function (window) {
    if (!window || window.scoped || window.usage_unknown || !Number.isFinite(window.utilization_pct)) return;
    if ((window.account || 0) !== (highest.account || 0) || window.quota_group !== highest.quota_group) return;
    if (window !== highest && window.reset_at && Date.parse(window.reset_at) <= now) return;
    // Untimed limits (Infinity) each stand alone; only timed ones share a duration.
    var duration = windowDurationSeconds(window);
    var key = isFinite(duration) ? duration : window;
    var kept = byKey.get(key);
    if (!kept || window.utilization_pct > kept.utilization_pct) byKey.set(key, window);
  });
  return sortUsageWindows(Array.from(byKey.values()));
}

// Without room for all, keep the shortest limit and the most used of the others.
// The highest limit is therefore always shown.
function topLimits(limits, max) {
  if (limits.length <= max) return limits;
  var others = limits.slice(1).sort(function (a, b) { return b.utilization_pct - a.utilization_pct; }).slice(0, max - 1);
  return limits.filter(function (limit, i) { return i === 0 || others.indexOf(limit) >= 0; });
}

function ringLimits(limits) {
  var shown = topLimits(limits, 2);
  return shown.map(function (limit, i) {
    var duration = windowDurationSeconds(limit);
    var color = shown.length > 1 ? (i ? COLOR.long : COLOR.base)
      : duration === Infinity ? COLOR.untimed : duration >= 7 * 86400 ? COLOR.long : COLOR.base;
    return { limit: limit, color: color };
  });
}

function limitTier(limit) {
  return limitReached(limit, limit.utilization_pct) ? 100 : limit.utilization_pct;
}

// One ring per limit, the shorter one outside. Flat ends, because round ones
// would close the gap of a nearly full inner ring.
function limitRings(h, limits, warn, high) {
  return h("svg", {
    xmlns: "http://www.w3.org/2000/svg", viewBox: "0 0 18 18", width: 18, height: 18, fill: "none", "aria-hidden": "true",
    "data-limit-rings": limits.length,
    style: { width: "18px", height: "18px", flex: "0 0 auto" }, // host buttons size icons with a class
  }, ringLimits(limits).map(function (ring, i) {
    var radius = i ? 4 : 7.7, length = 2 * Math.PI * radius;
    var pct = Math.max(0, Math.min(100, ring.limit.utilization_pct));
    var circle = { cx: 9, cy: 9, r: radius, strokeWidth: 2.4 };
    return h("g", { key: i },
      h("circle", Object.assign({ stroke: "rgba(130,140,160,0.3)" }, circle)),
      pct > 0 ? h("circle", Object.assign({
        stroke: tierColor(limitTier(ring.limit), warn, high, ring.color),
        strokeDasharray: Math.max(1, length * pct / 100).toFixed(2) + " " + length.toFixed(2),
        transform: "rotate(-90 9 9)",
      }, circle)) : null);
  }));
}

function limitShortName(limit) {
  var seconds = windowDurationSeconds(limit);
  if (seconds === Infinity) return limit.label || "";
  if (seconds === 86400) return "day";
  if (seconds === 7 * 86400) return "wk";
  if (seconds >= 28 * 86400 && seconds <= 31 * 86400) return "mo";
  if (seconds % 86400 === 0) return seconds / 86400 + "d";
  return seconds >= 3600 ? Math.round(seconds / 360) / 10 + "h" : Math.round(seconds / 60) + "m";
}

function limitPercentages(h, limits, warn, high) {
  return h("span", { style: { display: "inline-flex", gap: "6px", whiteSpace: "nowrap", fontVariantNumeric: "tabular-nums" } },
    topLimits(limits, 3).map(function (limit, i) {
      var color = tierColor(limitTier(limit), warn, high);
      // A lone limit without a time window needs no name beside the provider's icon.
      var name = limits.length === 1 && windowDurationSeconds(limit) === Infinity ? "" : limitShortName(limit);
      return h("span", { key: i, "data-limit": name || undefined },
        name ? h("span", { style: { color: "var(--muted-foreground)", fontWeight: 400 } }, name + " ") : null,
        h("span", color === COLOR.warn ? { className: WARN_TEXT_CLASS } : { style: { color: color === COLOR.high ? COLOR.problem : "var(--foreground)" } },
          fmtPct(limit.utilization_pct)));
    }));
}

// withRingColors marks the limits drawn as rings, so that the usage panel can
// serve as their legend.
function withRingColors(usage, mode, warn, high) {
  if (!usage || !topBarParts(mode).rings) return usage;
  // The dot shows the colour the ring is drawn in now, including the warning tiers.
  var colors = new Map(ringLimits(statusMeterDetail(usage, true).limits || []).map(function (ring) {
    return [ring.limit.source_limit || ring.limit, tierColor(limitTier(ring.limit), warn, high, ring.color)];
  }));
  function mark(limit) { return colors.has(limit) ? Object.assign({}, limit, { ring_color: colors.get(limit) }) : limit; }
  return Object.assign({}, usage, {
    windows: (usage.windows || []).map(mark),
    antigravity_quota_groups: usage.antigravity_quota_groups && usage.antigravity_quota_groups.map(function (group) {
      return Object.assign({}, group, { limits: (group.limits || []).map(mark) });
    }),
  });
}

function ringDot(h, limit) {
  return limit.ring_color ? h("span", { "aria-hidden": "true", "data-ring-dot": limit.ring_color, style: {
    display: "inline-block", width: "8px", height: "8px", marginRight: "6px", borderRadius: "9999px", background: limit.ring_color,
  } }) : null;
}

// The percentage, remaining capacity, and reset describe the same quota window.
function statusMeterDetail(usage, skipExpired, translation) {
  if (usage && usage.balance) return balanceDetail(usage.balance, translation);
  // omp can list an old reading beside fresh ones. A window that has ended must
  // not lead over another account's current one.
  if (usage && usage.provider === "omp") skipExpired = true;
  var windows = usageDisplayWindows(usage);
  var selected = null;
  var selectedPct = -1;
  var now = skipExpired ? Date.now() : 0;
  function peak(account, allowScoped) {
    return windows.reduce(function (best, window) {
      if (!window || (window.account || 0) !== account || window.usage_unknown || (!allowScoped && window.scoped)) return best;
      if (!Number.isFinite(window.utilization_pct)) return best;
      if (skipExpired && window.reset_at && Date.parse(window.reset_at) <= now) return best;
      return !best || window.utilization_pct > best.utilization_pct ? window : best;
    }, null);
  }
  // Scoped windows count only for an account that has nothing else.
  windows.map(function (window) { return (window && window.account) || 0; })
    .filter(function (account, i, all) { return all.indexOf(account) === i; })
    .forEach(function (account) {
      var window = peak(account, false) || peak(account, true);
      if (window && window.utilization_pct > selectedPct) {
        selected = window;
        selectedPct = window.utilization_pct;
      }
    });
  var pct = Math.max(0, Math.min(100, selectedPct < 0 ? 0 : selectedPct));
  // An omp limit can be exceeded, which its bar cannot show.
  var used = fmtPct(usage && usage.provider === "omp" ? Math.max(pct, selectedPct) : pct);
  var missingGemini = antigravityGeminiMissing(usage && usage.antigravity_quota_groups);
  var lastReported = missingGemini ? antigravityLastReportedPercent(usage) : undefined;
  return {
    window: selected,
    limits: selected && !missingGemini ? limitsBeside(windows, selected, now) : [],
    label: (selected && selected.label) || "usage",
    pct: pct,
    reached: limitReached(selected, pct),
    compactText: missingGemini ? lastReported : selected ? used : undefined,
    partialDescription: missingGemini ? antigravityPartialDescription(translation, lastReported) : "",
    usedPct: used,
    used: used + " used",
    remaining: fmtPct(100 - pct) + " remaining",
    reset: selected ? fmtReset(selected) : "",
  };
}

function toolbarQuotaWarning(usage, detail, warn) {
  if (detail.problem) return { text: providerShort(usage.provider) + ": " + detail.problem, tone: "danger" };
  if (!detail.window || (!detail.reached && detail.pct < (typeof warn === "number" ? warn : 75))) return null;
  var name = usage.antigravity_quota_groups ? detail.label : providerShort(usage.provider);
  if (!usage.antigravity_quota_groups && !/^(usage|primary|secondary|tertiary)$/i.test(detail.label)) name += " " + detail.label;
  return {
    text: name + (detail.reached ? " limit reached" : detail.pct >= 100 ? " at " + detail.usedPct : " limit nearly reached"),
    tone: detail.reached ? "danger" : "warning",
  };
}

// ---- icons ----------------------------------------------------------------
function gaugeIcon(h, size, color) {
  var s = size || 16;
  return h(
    "svg",
    {
      xmlns: "http://www.w3.org/2000/svg",
      width: s,
      height: s,
      viewBox: "0 0 24 24",
      fill: "none",
      stroke: color || "currentColor",
      strokeWidth: 2,
      strokeLinecap: "round",
      strokeLinejoin: "round",
      "aria-hidden": "true",
    },
    h("path", { d: "M12 14 L16 10" }),
    h("path", { d: "M3.34 19a10 10 0 1 1 17.32 0" }),
  );
}

// limitReached prefers the source's own verdict to the percentage: a limit can
// refuse work below 100%, and a counter at 100% can be informative only.
function limitReached(w, pct) {
  return w && typeof w.limit_reached === "boolean" ? w.limit_reached : pct >= 100;
}

// ---- one utilization window: label, thin bar, "X% used · resets …" --------
function cleanWindow(h, w, warn, high, pace, showLimitReached, scopedNote) {
  var pct = typeof w.utilization_pct === "number" ? w.utilization_pct : 0;
  var reached = limitReached(w, pct);
  var color = tierColor(reached ? 100 : pct, warn, high, w.ring_color);
  var reset = fmtReset(w);
  return h(
    "div",
    { style: { display: "flex", flexDirection: "column", gap: "6px" } },
    h("div", { style: { display: "flex", justifyContent: "space-between", gap: "8px", fontWeight: 700, fontSize: "13px" } },
      w.ring_color ? h("span", null, ringDot(h, w), w.label || "window") : w.label || "window",
      showLimitReached && reached ? h("span", { style: { color: COLOR.high, fontSize: "11px", fontWeight: 500 } }, "Limit reached") : null,
    ),
    w.usage_unknown ? null : h(
      "div",
      { role: "meter", "aria-label": (w.label || "Usage") + " used", "aria-valuemin": 0, "aria-valuemax": 100, "aria-valuenow": Math.max(0, Math.min(100, pct)), style: { height: "4px", borderRadius: "9999px", background: COLOR.track, overflow: "hidden" } },
      h("div", { style: { height: "100%", width: Math.max(0, Math.min(100, pct)) + "%", background: color, borderRadius: "9999px", transition: "width 240ms ease" } }),
    ),
    h(
      "div",
      { style: { display: "flex", justifyContent: "space-between", alignItems: "baseline", gap: "12px", fontSize: "11px" } },
      h("span", { style: { fontWeight: 600, fontVariantNumeric: "tabular-nums", opacity: 0.9 } }, w.usage_unknown ? w.detail || (showLimitReached && reached ? null : "Usage unknown") : fmtPct(pct) + " used"),
      reset ? h("span", { style: { opacity: 0.5 } }, reset) : null,
    ),
    w.detail && !w.usage_unknown ? h("div", { style: { fontSize: "10.5px", color: "var(--muted-foreground)" } }, w.detail) : null,
    pace ? h("div", { style: { fontSize: "11px", color: "var(--muted-foreground)", fontVariantNumeric: "tabular-nums" } }, pace) : null,
    scopedNote && w.scoped ? h("div", { style: { fontSize: "10.5px", color: "var(--muted-foreground)", opacity: 0.8 } }, "Scoped to a separate allowance") : null,
  );
}

// omp provider IDs that differ from the ID the same brand has here.
var OMP_ICON_IDS = {
  anthropic: "claude", "openai-codex": "codex", "github-copilot": "copilot", "xai-oauth": "grok",
  "opencode-go": "opencodego", "google-ai-ultra": "gemini",
};

// ompWindows shows each omp account as a box: its provider's icon, its name and
// its limits. The box matches the ones Settings draws around quotas.
function ompWindows(h, p, warn, high) {
  var accounts = [];
  (p.windows || []).forEach(function (w) {
    var last = accounts[accounts.length - 1];
    if (last && last[0].account === w.account) last.push(w);
    else accounts.push([w]);
  });
  return accounts.map(function (windows) {
    var account = windows[0].account, read = windows[0].fetched_at;
    // omp can return an older reading for one account.
    var old = Date.parse(p.fetched_at) - Date.parse(read) >= 10 * 60e3;
    var provider = (p.account_providers || [])[account - 1];
    var name = ((p.accounts || [])[account - 1] || "Account " + account).split(" · ");
    var rest = name.slice(1).concat(old ? "updated " + relTime(read) : []);
    return h("div", { key: account, "data-usage-account": account, style: { display: "flex", flexDirection: "column", gap: "10px", minWidth: 0, padding: "10px 12px", border: "1px solid var(--border)", borderRadius: "8px" } },
      h("div", { style: { display: "flex", alignItems: "flex-start", gap: "7px", fontSize: "12px", lineHeight: "16px" } },
        provider ? h("span", { style: { display: "inline-flex", flex: "0 0 auto", paddingTop: "1px" } }, providerIcon(h, OMP_ICON_IDS[provider] || provider, 14)) : null,
        h("span", { style: { minWidth: 0, overflowWrap: "anywhere", color: "var(--muted-foreground)" } },
          h("span", { style: { fontWeight: 600, color: "var(--foreground)" } }, name[0]),
          rest.length ? " · " + rest.join(" · ") : null)),
      sortUsageWindows(windows).map(function (w, i) {
        // The verdict is as old as the response, which can outlive the reset.
        var ended = w.reset_at && Date.parse(w.reset_at) <= Date.now();
        return h("div", { key: i }, cleanWindow(h, Object.assign({}, w, { label: w.account_label || w.label }, ended ? { limit_reached: false } : null), warn, high, paceText(w.pace), true));
      }),
      resetCreditsSection(h, (p.account_reset_credits || [])[account - 1]));
  });
}

function ompWarning(h, p) {
  return p.provider === "omp" && p.detail_warning
    ? h("p", { role: "note", style: { margin: 0, fontSize: "11px", lineHeight: 1.4, color: "var(--muted-foreground)" } }, p.detail_warning) : null;
}

function providerWindows(h, p, warn, high, translation) {
  var windows = p.windows || [];
  if (p.antigravity_quota_groups) return antigravityQuotaGroups(h, p, warn, high, translation);
  if (p.provider === "omp") return ompWindows(h, p, warn, high);
  var paceFor = [p.pace_primary, p.pace_secondary];
  if (p.provider !== "cursor") {
    return sortUsageWindows(windows).map(function (w, i) {
      var sourceIndex = windows.indexOf(w);
      var pace = p.provider === "codex" ? w.pace : sourceIndex < 2 ? paceFor[sourceIndex] : null;
      return h("div", { key: i }, cleanWindow(h, w, warn, high, paceText(pace), false, p.provider === "mistral" && p.source === "billing"));
    });
  }
  // Missing plan-specific metrics are distinct from a reported 0% usage.
  var labels = ["Total Usage", "Auto Usage", "API Usage"];
  var rows = labels.map(function (label, index) {
    var w = windows.find(function (entry) { return entry.label === label; });
    return h("div", { key: label }, w ? cleanWindow(h, w, warn, high, paceText(paceFor[index]), true, false) : h(
      "div", { style: { display: "flex", justifyContent: "space-between", gap: "8px", fontSize: "12px" } },
      h("span", { style: { fontWeight: 600 } }, label),
      h("span", { style: { color: "var(--muted-foreground)" } }, "Not reported"),
    ));
  });
  sortUsageWindows(windows.filter(function (w) { return labels.indexOf(w.label) < 0; })).forEach(function (w) {
    rows.push(h("div", { key: w.label }, cleanWindow(h, w, warn, high, "", true, false)));
  });
  return rows;
}

function antigravityLimit(h, group, limit, index, warn, high) {
  var unknown = !antigravityLimitReported(limit);
  var pct = Math.max(0, Math.min(100, limit.utilization_pct));
  var reset = fmtReset(limit);
  var value = unknown ? "Not reported" : fmtPct(pct) + " used";
  return h("div", { key: index, style: { display: "grid", gap: "3px", fontSize: "11px" } },
    h("div", { style: { display: "flex", alignItems: "baseline", justifyContent: "space-between", gap: "6px", flexWrap: "wrap" } },
      h("span", null, ringDot(h, limit), limit.label),
      h("strong", { style: { fontVariantNumeric: "tabular-nums" } }, value)),
    unknown ? null : h("div", { role: "meter", "aria-label": group + " " + limit.label + " usage",
      "aria-valuemin": 0, "aria-valuemax": 100, "aria-valuenow": pct, "aria-valuetext": value,
      style: { height: "3px", borderRadius: "9999px", background: COLOR.track, overflow: "hidden" } },
      h("div", { style: { height: "100%", width: pct + "%", background: tierColor(pct, warn, high, limit.ring_color) } })),
    reset && reset.toLowerCase() !== "quota available"
      ? h("span", { style: { color: "var(--muted-foreground)" } }, reset) : null,
  );
}

function antigravityQuotaGroups(h, usage, warn, high, translation) {
  var groups = usage.antigravity_quota_groups;
  var rows = groups.map(function (group, index) {
    var limits = sortUsageWindows(group.limits || []);
    var full = limits.length === 2 &&
      limits.some(function (limit) { return limit.label === "Weekly"; }) &&
      limits.some(function (limit) { return limit.label === "5-hour"; }) &&
      limits.every(function (limit) { return !limit.usage_unknown && limit.utilization_pct === 0; });
    var title = h("strong", { style: { fontSize: "13px" } }, group.label);
    var content = h("div", { style: { display: "grid", gap: "8px", marginTop: "6px" } },
      limits.map(function (limit, i) { return antigravityLimit(h, group.label, limit, i, warn, high); }),
      group.models && group.models.length
        ? h("details", null,
          h("summary", { className: "provider-quota-summary", style: { fontSize: "11px", color: "var(--muted-foreground)" } }, "Models included"),
          h("ul", { style: { listStyleType: "disc", margin: "4px 0 0", paddingLeft: "18px", fontSize: "11px" } },
            group.models.map(function (model) { return h("li", { key: model }, model); })))
        : null,
    );
    if (full) {
      return h("details", { key: index, "data-antigravity-quota-group": group.label },
        h("summary", { className: "provider-quota-summary", style: { fontSize: "11px" } }, title,
          h("span", { style: { color: "var(--muted-foreground)", marginLeft: "6px" } }, "Both limits available")),
        content);
    }
    return h("section", { key: index, "aria-label": group.label, "data-antigravity-quota-group": group.label }, title, content);
  });
  if (antigravityGeminiMissing(groups)) {
    rows.unshift(h("p", { key: "gemini-unavailable", style: { margin: 0, fontSize: "12px", color: "var(--muted-foreground)" } },
      antigravityPartialDescription(translation, antigravityLastReportedPercent(usage))));
  }
  return rows;
}

function spendAmount(amount, currency) {
  try { return new Intl.NumberFormat(undefined, { style: "currency", currency: currency, minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(amount); }
  catch (_err) { return amount.toFixed(2) + " " + currency; }
}

// Update an open view at Cursor's day boundary, at omp's resets and when a saved
// omp reset expires, without waiting for a network poll. All usage surfaces share this hook and clean up on
// unmount.
function useUsageExpiry(React, report) {
  var tick = React.useState(0);
  // Effects can run later than the render whose content they keep current.
  var now = Date.now();
  React.useEffect(function () {
    var expiresAt = Infinity;
    function until(time) {
      var at = Date.parse(time);
      if (at > now) expiresAt = Math.min(expiresAt, at);
    }
    ((report && report.providers) || []).forEach(function (provider) {
      if (provider.provider === "omp") {
        (provider.windows || []).forEach(function (w) { until(w.reset_at); });
        (provider.account_reset_credits || []).forEach(function (resets) {
          ((resets && resets.credits) || []).forEach(function (credit) { until(credit.expires_at); });
        });
      }
      var daily = provider.daily_usage;
      if (provider.provider !== "cursor" || !daily) return;
      if (Date.parse(daily.start_at) <= now) until(daily.end_at);
    });
    if (!isFinite(expiresAt)) return;
    var timer = setTimeout(function () { tick[1](function (value) { return value + 1; }); }, Math.max(0, Math.min(expiresAt - Date.now(), 2147483647))); // the longest delay browsers accept
    return function () { clearTimeout(timer); };
  }, [report, tick[0]]);
}

function cursorExtrasPanel(h, p, translation) {
  if (p.provider !== "cursor") return null;
  var daily = p.daily_usage;
  if (daily && !(Date.parse(daily.start_at) <= Date.now() && Date.now() < Date.parse(daily.end_at))) daily = null;
  var spend = p.extra_usage;
  var spendLabel = spend && spend.label
    ? spend.label
    : spend && spend.scope === "team" ? "Extra Usage · team" : "Extra Usage";
  return h("section", { "aria-label": "Cursor usage details", style: { display: "flex", flexDirection: "column", gap: "12px", fontSize: "11px", fontVariantNumeric: "tabular-nums" } },
    h("div", { style: { display: "flex", flexDirection: "column", gap: "6px" } },
      h("div", { style: { display: "flex", justifyContent: "space-between", gap: "8px", alignItems: "baseline" } },
        h("span", { style: { fontSize: "12px", fontWeight: 600 } }, spendLabel),
        h("span", { style: { color: "var(--muted-foreground)", textAlign: "right" } }, spend ? spendAmount(spend.used, spend.currency) + " spent" : "Not reported"),
      ),
      spend && typeof spend.limit === "number" && spend.limit > 0
        ? h("span", { style: { color: "var(--muted-foreground)" } }, "Limit " + spendAmount(spend.limit, spend.currency) + (spend.scope === "team" ? " · shared across the team" : "")) : null,
    ),
    h("div", { style: { display: "flex", flexDirection: "column", gap: "6px" } },
      h("div", { style: { display: "flex", justifyContent: "space-between", gap: "8px", alignItems: "baseline" } },
        h("span", { style: { fontSize: "12px", fontWeight: 600 } }, translatedText(translation, "cursorDailyUsage", "Daily Usage")),
        h("span", { style: { color: "var(--muted-foreground)", textAlign: "right" } }, daily ? spendAmount(daily.used, daily.currency) + " " + translatedText(translation, "cursorDailySpendSuffix", "spent") : translatedText(translation, "cursorDailyNotReported", "Not reported")),
      ),
      h("span", { style: { color: "var(--muted-foreground)" } }, translatedText(translation, "cursorDailyTodayUtc", "Today · UTC")),
    ),
    p.detail_warning ? h("p", { style: { margin: 0, fontSize: "10.5px", lineHeight: 1.5, color: "var(--muted-foreground)" } }, p.detail_warning) : null,
  );
}

function cursorTeamLabel(h, p) {
  if (p.provider !== "cursor" || !p.team_id) return null;
  return h("div", { style: { fontSize: "10.5px", color: "var(--muted-foreground)", overflowWrap: "anywhere" } },
    p.team_name ? p.team_name + " · Team " + p.team_id : "Team " + p.team_id);
}

// paceText condenses a codexbar pace side to its first clause, e.g.
// "58% in reserve | Expected 65% used | Lasts until reset" -> "58% in reserve".
function paceText(pace) {
  if (!pace || !pace.summary) return "";
  return String(pace.summary).split("|")[0].trim();
}

// relTime renders an RFC3339 timestamp as "just now" / "3m ago" / "2h ago".
function relTime(iso) {
  if (!iso) return "";
  var ms = Date.now() - new Date(iso).getTime();
  if (!isFinite(ms)) return "";
  var mins = Math.floor(ms / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return mins + "m ago";
  var hrs = Math.floor(mins / 60);
  if (hrs < 24) return hrs + "h ago";
  return Math.floor(hrs / 24) + "d ago";
}

// providerShort is the compact tab label (e.g. "Codex / OpenAI" -> "Codex").
function providerShort(id) {
  return providerLabel(id).split(" / ")[0];
}

// The session top-bar is a personal, client-side view. Keep its last selected
// provider separate from the server's display_pill_providers configuration,
// which is still used by the optional global status display.
var TOP_BAR_PROVIDER_PREFERENCE_KEY = "kandev-provider-usage.top-bar-provider";

function topBarPreferenceStorage(storage) {
  if (storage) return storage;
  try {
    return window.localStorage || null;
  } catch (_err) {
    // Browser privacy modes can deny localStorage; selection still works for
    // the current component lifetime in that case.
    return null;
  }
}

function readTopBarProviderPreference(storage) {
  var store = topBarPreferenceStorage(storage);
  if (!store || !store.getItem) return "";
  try {
    return String(store.getItem(TOP_BAR_PROVIDER_PREFERENCE_KEY) || "");
  } catch (_err) {
    return "";
  }
}

function saveTopBarProviderPreference(provider, storage) {
  var store = topBarPreferenceStorage(storage);
  if (!store || !store.setItem || !provider) return;
  try {
    store.setItem(TOP_BAR_PROVIDER_PREFERENCE_KEY, String(provider));
  } catch (_err) {
    // Keep the live selection even if persisting it is unavailable.
  }
}

// Provider tab order is another personal client preference, kept separately
// from the server-driven provider list. Unknown or temporarily absent providers
// are never dropped from the snapshot; they simply follow the saved order.
var TOP_BAR_PROVIDER_ORDER_KEY = "kandev-provider-usage.top-bar-provider-order";

function normalizeProviderOrder(value) {
  var list = Array.isArray(value) ? value : [];
  var out = [];
  var seen = Object.create(null);
  list.forEach(function (id) {
    if (typeof id !== "string" || !id || seen[id]) return;
    seen[id] = true;
    out.push(id);
  });
  return out;
}

function readTopBarProviderOrder(storage) {
  var store = topBarPreferenceStorage(storage);
  if (!store || !store.getItem) return [];
  try {
    return normalizeProviderOrder(JSON.parse(String(store.getItem(TOP_BAR_PROVIDER_ORDER_KEY) || "[]")));
  } catch (_err) {
    return [];
  }
}

function saveTopBarProviderOrder(order, storage) {
  var store = topBarPreferenceStorage(storage);
  if (!store || !store.setItem) return;
  try {
    store.setItem(TOP_BAR_PROVIDER_ORDER_KEY, JSON.stringify(normalizeProviderOrder(order)));
  } catch (_err) {
    // Live ordering still works when localStorage is unavailable.
  }
}

function orderProviders(providers, order) {
  var list = providers || [];
  var preference = normalizeProviderOrder(order);
  if (!preference.length) return list.slice();
  var byId = Object.create(null);
  list.forEach(function (provider) {
    if (provider && provider.provider) byId[provider.provider] = provider;
  });
  var out = [];
  var used = Object.create(null);
  preference.forEach(function (id) {
    if (byId[id] && !used[id]) {
      out.push(byId[id]);
      used[id] = true;
    }
  });
  list.forEach(function (provider) {
    var id = provider && provider.provider;
    if (!id || used[id]) return;
    used[id] = true;
    out.push(provider);
  });
  return out;
}

function reorderProviderPreference(savedOrder, visibleIds, sourceId, targetId) {
  var orderedIds = orderProviders(
    (visibleIds || []).map(function (id) { return { provider: id }; }),
    savedOrder,
  ).map(function (provider) { return provider.provider; });
  var from = orderedIds.indexOf(sourceId);
  var to = orderedIds.indexOf(targetId);
  if (from < 0 || to < 0 || from === to) return normalizeProviderOrder(savedOrder);
  var next = orderedIds.slice();
  next.splice(to, 0, next.splice(from, 1)[0]);
  normalizeProviderOrder(savedOrder).forEach(function (id) {
    if (next.indexOf(id) < 0) next.push(id);
  });
  return normalizeProviderOrder(next);
}

var providerOrderListeners = new Set();

function useTopBarProviderOrderPreference(React) {
  var preference = React.useState(readTopBarProviderOrder);
  var setOrder = preference[1];
  React.useEffect(function () {
    providerOrderListeners.add(setOrder);
    return function () { providerOrderListeners.delete(setOrder); };
  }, []);
  return [preference[0], function (order) {
    var normalized = normalizeProviderOrder(order);
    saveTopBarProviderOrder(normalized);
    providerOrderListeners.forEach(function (listener) { listener(normalized); });
  }];
}

// topBarSelectedProvider resolves the client preference against the latest
// overview without overwriting it. This lets a temporarily absent saved
// provider return on a later refresh, while a panel always has a useful tab.
function topBarSelectedProvider(providers, saved) {
  var list = providers || [];
  // Legacy alias: the saved id was `opencode` before the Go-CLI provider
  // (opencodego) replaced it; keep honoring the stored selection.
  if (saved === "opencode") saved = "opencodego";
  return providerByName(list, saved) || list[0] || null;
}

var providerPreferenceListeners = new Set();

function useTopBarProviderPreference(React) {
  var preference = React.useState(readTopBarProviderPreference);
  var setProvider = preference[1];
  React.useEffect(function () {
    providerPreferenceListeners.add(setProvider);
    return function () { providerPreferenceListeners.delete(setProvider); };
  }, []);
  return [preference[0], function (provider) {
    saveTopBarProviderPreference(provider);
    providerPreferenceListeners.forEach(function (listener) { listener(provider); });
  }];
}

// A tab picked by hand while following holds until the session changes. It is
// shared by the top bar and the status bar.
var sessionPin = null;
var sessionPinListeners = new Set();

function setSessionPin(pin) {
  sessionPin = pin;
  sessionPinListeners.forEach(function (listener) { listener(pin); });
}

// useShownProvider is the saved tab, or the focused session's provider when the
// operator turned that on. Without a usage card for it, the saved tab stays.
function useShownProvider(React, host, data, ctx) {
  var preference = useTopBarProviderPreference(React);
  var saved = preference[0];
  var sessionId = data && data.follow_session ? ctx.activeSessionId || "" : "";
  var taskId = ctx.activeTaskId || ctx.taskId || "";
  var resolvedHook = React.useState(null);
  var resolved = resolvedHook[0], setResolved = resolvedHook[1];
  var pinHook = React.useState(sessionPin);
  var setPin = pinHook[1];
  React.useEffect(function () {
    sessionPinListeners.add(setPin);
    return function () { sessionPinListeners.delete(setPin); };
  }, []);
  React.useEffect(function () {
    if (!sessionId) return undefined;
    var current = true;
    if (sessionPin && sessionPin.session !== sessionId) setSessionPin(null);
    host.api.fetch("webhooks/session-provider?task_id=" + encodeURIComponent(taskId) + "&active=" + encodeURIComponent(sessionId))
      .then(function (response) { return response.ok === false ? null : response.json(); })
      .then(function (body) { if (current) setResolved({ session: sessionId, provider: body && body.provider || "" }); })
      .catch(function () {}); // the saved tab stays
    return function () { current = false; };
  }, [sessionId, taskId]);

  var shown = saved;
  if (sessionId) {
    var followed = resolved && resolved.session === sessionId ? resolved.provider : "";
    if (sessionPin && sessionPin.session === sessionId) shown = sessionPin.provider;
    else if (providerByName(data.providers, followed)) shown = followed;
  }
  return [shown, function (provider) {
    preference[1](provider);
    if (sessionId) setSessionPin({ session: sessionId, provider: provider });
  }];
}

// Long-lived credits need calendar dates, not day-and-hour ticking counters.
// Keep the exact local timestamp available in the expanded inventory as well.
function resetCreditExpiry(at, now) {
  var date = new Date(at || "");
  var ms = date.getTime() - now;
  if (!isFinite(ms) || ms <= 0) return null;
  var unit = ms >= 86400000 ? "day" : ms >= 3600000 ? "hour" : "minute";
  var value = Math.floor(ms / (unit === "day" ? 86400000 : unit === "hour" ? 3600000 : 60000));
  var relative = value ? value + " " + unit + (value === 1 ? "" : "s") : "under 1 minute";
  return {
    label: date.toLocaleDateString(undefined, { month: "short", day: "numeric" }) + " · " + relative,
    exact: date.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "long" }),
  };
}

// Manual resets are an inventory, separate from scheduled quota resets. Filter
// at render time too: an available credit can expire between backend polls.
function resetCreditsPanel(h, provider) {
  return resetCreditsSection(h, provider.provider === "codex" && provider.reset_credits);
}

function resetCreditsSection(h, data) {
  if (!data) return null;
  var now = Date.now();
  var inventory = data.credits || [];
  function expiryTime(credit) {
    var ms = credit.expires_at ? new Date(credit.expires_at).getTime() : NaN;
    return isFinite(ms) ? ms : Infinity;
  }
  var available = inventory.filter(function (credit) {
    return credit.status === "available" && expiryTime(credit) > now;
  }).sort(function (a, b) { return expiryTime(a) - expiryTime(b); });
  // Use inventory when present, falling back to the provider's count/summary
  // when it reports availability without the individual credit details.
  var count = inventory.length ? available.length : data.available_count;
  var summary = typeof count === "number" ? count + " available" : data.summary;
  if (!summary) return null;

  var entries = available;
  if (!inventory.length && count !== 0 && resetCreditExpiry(data.next_expires_at, now)) {
    entries = [{ expires_at: data.next_expires_at }];
  }
  var nearest = entries.length && resetCreditExpiry(entries[0].expires_at, now);
  var heading = h(
    entries.length ? "summary" : "div",
    { style: { display: "flex", alignItems: "center", gap: "8px", minHeight: entries.length ? "44px" : "28px" } },
    h(
      "span",
      { style: { display: "flex", flexDirection: "column", gap: "3px", flex: 1, minWidth: 0 } },
      h(
        "span",
        { style: { display: "flex", justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        h("span", { style: { fontWeight: 500, fontSize: "12px" } }, "Manual resets"),
        h("span", { style: { fontWeight: 500, fontSize: "10px", padding: "1px 6px", borderRadius: "999px", background: "var(--muted)" } }, summary),
      ),
      entries.length
        ? h("span", { style: { color: "var(--muted-foreground)" } }, nearest ? "Next expires " + nearest.label : "Expiry not reported")
        : null,
    ),
    entries.length
      ? h(
          "svg",
          { className: "provider-reset-chevron", width: 12, height: 12, viewBox: "0 0 12 12", fill: "none", stroke: "currentColor", strokeWidth: 1.5, "aria-hidden": "true", focusable: false, style: { flex: "0 0 auto", color: "var(--muted-foreground)" } },
          h("path", { d: "m3 4.5 3 3 3-3", strokeLinecap: "round", strokeLinejoin: "round" }),
        )
      : null,
  );
  return h(
    "section",
    { className: "provider-reset-credits", "aria-label": "Manual resets", style: { borderTop: "1px solid var(--border)", paddingTop: "6px", color: "var(--foreground)", fontSize: "11px", lineHeight: 1.5, fontVariantNumeric: "tabular-nums" } },
    entries.length
      ? h(
          "details",
          null,
          heading,
          h(
            "ul",
            { "aria-label": "Reset credit expirations", style: { listStyle: "none", margin: 0, padding: "8px 0 2px", display: "flex", flexDirection: "column", gap: "8px" } },
            entries.map(function (credit, i) {
              var expiry = resetCreditExpiry(credit.expires_at, now);
              return h(
                "li",
                { key: i },
                expiry
                  ? h(
                      "time",
                      { dateTime: credit.expires_at, title: expiry.exact, style: { display: "flex", flexDirection: "column", gap: "1px" } },
                      h("span", null, expiry.label),
                      h("span", { style: { color: "var(--muted-foreground)", fontSize: "10px" } }, expiry.exact),
                    )
                  : h("span", { style: { color: "var(--muted-foreground)" } }, "Expiry not reported"),
              );
            }),
          ),
        )
      : heading,
  );
}

// ---- one provider's panel (name, usage, refresh footer) --------
function copilotCreditsPanel(h, usage, warn, high) {
  var credits = usage && usage.provider === "copilot" && usage.copilot_credits;
  if (!credits || typeof credits.used !== "number" || !isFinite(credits.used) || credits.used < 0) return null;
  function count(value) { return value.toLocaleString("en-US", { maximumFractionDigits: 3 }); }
  var hasAllowance = typeof credits.allowance === "number" && isFinite(credits.allowance) && credits.allowance > 0;
  var caption = count(credits.used) + (hasAllowance ? " / " + count(credits.allowance) : "") + " AI credits";
  var percent = hasAllowance ? Math.max(0, Math.min(100, credits.used / credits.allowance * 100)) : 0;
  var reset = fmtReset(credits);
  return h("section", { "aria-label": "Copilot AI credits", style: { display: "flex", flexDirection: "column", gap: "6px", fontSize: "11px", fontVariantNumeric: "tabular-nums" } },
    h("div", { style: { fontWeight: 600, fontSize: "12px" } }, caption),
    hasAllowance ? h("div", { role: "meter", "aria-label": "AI credit allowance used", "aria-valuemin": 0,
      "aria-valuemax": credits.allowance, "aria-valuenow": Math.min(credits.used, credits.allowance), "aria-valuetext": caption,
      style: { height: "4px", borderRadius: "9999px", overflow: "hidden", background: COLOR.track } },
      h("div", { style: { height: "100%", width: percent + "%", background: tierColor(percent, warn, high), borderRadius: "9999px" } })) : null,
    h("div", { style: { color: "var(--muted-foreground)", lineHeight: 1.5 } },
      hasAllowance ? "Configured monthly allowance" : "Monthly allowance not reported",
      reset ? " · " + reset : null),
  );
}

function codexCreditBalanceRow(h, usage, translation) {
  var remaining = usage.codex_credits_remaining;
  if (usage.provider !== "codex" || !Number.isFinite(remaining)) return null;
  return h(
    "dl",
    { style: { display: "flex", justifyContent: "space-between", alignItems: "baseline", gap: "8px",
      margin: 0, borderTop: "1px solid var(--border)", paddingTop: "10px", fontSize: "12px", lineHeight: 1.5 } },
    h("dt", { style: { fontWeight: 600 } }, translatedText(translation, "codexCreditsRemaining")),
    h("dd", { style: { margin: 0, fontSize: "13px", fontWeight: 650, fontVariantNumeric: "tabular-nums" } },
      remaining.toLocaleString()),
  );
}

function balancePanel(h, usage, translation) {
  if (!usage.balance) return null;
  var detail = balanceDetail(usage.balance, translation);
  function row(label, value, style) {
    return h("div", { key: label, style: Object.assign({ display: "flex", justifyContent: "space-between", alignItems: "baseline", gap: "12px" }, style) },
      h("dt", null, label),
      h("dd", { style: { margin: 0, textAlign: "right", overflowWrap: "anywhere", fontVariantNumeric: "tabular-nums" } }, value));
  }
  return h("div", { style: { display: "flex", flexDirection: "column", gap: "6px", fontSize: "11px", lineHeight: 1.5 } },
    h("dl", { style: { display: "flex", flexDirection: "column", gap: "4px", margin: 0 } },
      row(detail.label, detail.used, { fontSize: "13px", fontWeight: 650, color: detail.problem ? COLOR.problem : undefined }),
      (usage.balance.rows || []).map(function (item) { return row(item.label, item.value, { color: "var(--muted-foreground)" }); })),
    usage.balance.note ? h("p", { style: { margin: 0, color: "var(--muted-foreground)", overflowWrap: "anywhere" } }, usage.balance.note) : null,
  );
}

// The top bar, status bar and settings each own their own snapshot. Discard
// pending responses in all three when the shared host login changes.
var openCodeViews = new Set();
var switchingOpenCode = false;

function switchOpenCode(host, data, id) {
  if (switchingOpenCode || !id || id === data.active) return;
  switchingOpenCode = true;
  openCodeViews.forEach(function (update) { update(true); });
  host.api.fetch("webhooks/opencode-account", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ id: id, active: data.active || "" }),
  }).then(function (response) {
    return response.json().then(function (result) {
      if (!response.ok || result.error) throw new Error(result.error || "Could not switch OpenCode accounts.");
    });
  }).then(function () { finish(""); }, function (error) { finish(error.message || "Refresh to verify the active account."); });

  function finish(error) {
    switchingOpenCode = false;
    openCodeViews.forEach(function (update) { update(false, error); });
  }
}

function useOpenCodeUpdates(React, setState, invalidate, reload) {
  React.useEffect(function () {
    function update(starting, error) {
      invalidate();
      setState(function (s) {
        if (!s.data) return s;
        var data = Object.assign({}, s.data, {
          providers: (s.data.providers || []).filter(function (p) { return p.provider !== "opencodego"; }),
          opencode_accounts: { pending: !error, error: error, accounts: [] },
        });
        return { data: data, loading: !error, error: null };
      });
      if (!starting) reload(error);
    }
    openCodeViews.add(update);
    return function () { openCodeViews.delete(update); };
  }, []);
}

function openCodePicker(host, data, disabled, inPanel) {
  if (!data) return null;
  var h = host.jsx, accounts = data.accounts || [];
  var error = data.error || data.switchError;
  if (data.pending) return inPanel ? null : h("div", { role: "status" }, "Refreshing account…");
  var alert = error ? h("div", { role: "alert", style: { fontSize: "12px" } }, error) : null;
  if (data.error || accounts.length < 2) return alert;

  var select = h("select", {
    "aria-label": "Shared OpenCode account", value: data.active || "", disabled: !!disabled,
    className: inPanel ? undefined : "provider-settings-control",
    style: inPanel ? {
      appearance: "none", boxSizing: "border-box", width: "100%", minWidth: 0, minHeight: "34px",
      color: "inherit", background: "var(--background)", border: "1px solid var(--border)",
      borderRadius: "6px", padding: "4px 8px", paddingInlineEnd: "32px", textOverflow: "ellipsis",
    } : undefined,
    onChange: function (event) { switchOpenCode(host, data, event.target.value); },
  }, !data.active ? h("option", { value: "", disabled: true }, "Choose an account") : null,
  accounts.map(function (account, i) {
    var duplicate = accounts.some(function (a) { return a.id !== account.id && a.label === account.label; });
    var label = account.label || "Account";
    return h("option", { key: account.id, value: account.id }, duplicate ? label + " (" + (i + 1) + ")" : label);
  }));
  var field = h("div", { style: { minWidth: 0, marginTop: inPanel ? "8px" : 0 } },
    h("label", { style: { display: "block", fontSize: inPanel ? "12px" : "13px", fontWeight: 600 } },
      "Shared account", h("span", {
        className: inPanel ? undefined : "provider-settings-select",
        style: { display: "block", position: "relative", marginTop: "6px", fontWeight: 400 },
      }, select, inPanel ? h("span", { "aria-hidden": true, style: {
        position: "absolute", top: "50%", insetInlineEnd: "14px", width: "8px", height: "8px",
        boxSizing: "border-box", border: "solid var(--muted-foreground)", borderWidth: "0 1.5px 1.5px 0",
        transform: "translateY(-75%) rotate(45deg)", pointerEvents: "none",
      } }) : null)),
    h("p", { style: { fontSize: "12px", opacity: 0.7, lineHeight: 1.5, margin: "6px 0 0" } },
      inPanel ? "Changes the login for everyone on this host." : "Applies immediately. Running sessions may keep their previous account."),
  );
  if (!inPanel) return h("div", { style: { minWidth: 0 } }, field, alert);
  return h("div", { style: { fontSize: "12px" } },
    alert,
    h("details", null, h("summary", { style: { cursor: "pointer", color: "var(--muted-foreground)", padding: "4px 0" } }, "Advanced"), field));
}

function providerPanel(host, p, warn, high, generatedAt, reload, translation, accounts, loading, feedback) {
  var h = host.jsx;
  var windows = p.windows || [];
  var creditBalance = codexCreditBalanceRow(h, p, translation);

  return h(
    "div",
    { style: { display: "flex", flexDirection: "column", gap: "13px" } },
    // header: provider name and plan
    h(
      "div",
      { style: { display: "flex", flexDirection: "column", gap: "2px" } },
      h(
        "div",
        { style: { display: "flex", justifyContent: "space-between", alignItems: "baseline", gap: "10px" } },
        h("span", { style: { fontWeight: 700, fontSize: "14px" } }, providerLabel(p.provider)),
        p.plan ? h("span", { style: { fontSize: "11.5px", opacity: 0.55, textAlign: "right", whiteSpace: "nowrap" } }, p.plan) : null,
      ),
      cursorTeamLabel(h, p),
    ),
    windows.length || p.antigravity_quota_groups || p.provider === "cursor"
      ? h(
          "div",
          { style: { display: "flex", flexDirection: "column", gap: "13px" } },
          providerWindows(h, p, warn, high, translation),
        )
      : p.detail || p.copilot_credits || creditBalance || p.balance
        ? null
        : h("div", { style: { fontSize: "12px", opacity: 0.55 } }, "No rate-limit windows reported."),
    balancePanel(h, p, translation),
    creditBalance,
    resetCreditsPanel(h, p),
    copilotCreditsPanel(h, p, warn, high),
    cursorExtrasPanel(h, p, translation),
    // Augment consumption + pace, sober, below the bar.
    p.detail
      ? h(
          "div",
          { style: { display: "flex", flexDirection: "column", gap: "2px", marginTop: windows.length ? "-2px" : "0" } },
          h("div", { style: { fontSize: "11.5px", opacity: 0.75, fontVariantNumeric: "tabular-nums" } }, p.detail),
          p.detail_extra ? h("div", { style: { fontSize: "10.5px", opacity: 0.45, fontVariantNumeric: "tabular-nums" } }, p.detail_extra) : null,
        )
      : null,
    p.provider === "opencodego" ? openCodePicker(host, accounts, loading, true) : null,
    ompWarning(h, p),
    h(
      "footer",
      { style: { display: "flex", justifyContent: "space-between", alignItems: "center", borderTop: "1px solid var(--border)", paddingTop: "8px", fontSize: "11px" } },
      h("span", { role: "status", "aria-live": "polite", style: { color: "var(--muted-foreground)" } }, loading ? "Refreshing usage…" : feedback || "Updated " + relTime(p.fetched_at || generatedAt)),
      h("button", {
        type: "button", onClick: reload, disabled: loading, "aria-busy": !!loading, className: "provider-usage-refresh",
        style: { display: "inline-flex", alignItems: "center", gap: "5px", borderRadius: "6px",
          background: "var(--muted)", border: "none", cursor: "pointer", color: "inherit", fontSize: "11px", fontWeight: 500 },
      }, loading && host.ui.Spinner ? h(host.ui.Spinner, { style: { width: "12px", height: "12px" } }) : refreshGlyph(h), loading ? "Refreshing…" : "Refresh"),
    ),
  );
}

// ---- provider tab strip --------------------------------------
var draggedProviderId = null;
var draggedProviderNode = null;
var dragTargetNode = null;

function clearDragTarget() {
  if (dragTargetNode && dragTargetNode.removeAttribute) dragTargetNode.removeAttribute("data-drop-target");
  dragTargetNode = null;
}

function startTabDrag(event, id) {
  draggedProviderId = id;
  draggedProviderNode = event && event.currentTarget || null;
  clearDragTarget();
  if (draggedProviderNode && draggedProviderNode.setAttribute) draggedProviderNode.setAttribute("data-dragging", "true");
  if (event && event.dataTransfer) {
    try {
      event.dataTransfer.effectAllowed = "move";
      event.dataTransfer.setData("text/plain", id);
    } catch (_err) {}
  }
}

function overTabDrag(event, id, onReorder) {
  if (!onReorder) return;
  if (event && event.preventDefault) event.preventDefault();
  if (event && event.dataTransfer) {
    try { event.dataTransfer.dropEffect = "move"; } catch (_err) {}
  }
  if (!draggedProviderId || draggedProviderId === id) {
    clearDragTarget();
    return;
  }
  clearDragTarget();
  dragTargetNode = event && event.currentTarget || null;
  if (dragTargetNode && dragTargetNode.setAttribute) dragTargetNode.setAttribute("data-drop-target", "true");
}

function leaveTabDrag(event) {
  if (dragTargetNode && event && dragTargetNode === event.currentTarget) clearDragTarget();
}

function finishTabDrag() {
  if (draggedProviderNode && draggedProviderNode.removeAttribute) draggedProviderNode.removeAttribute("data-dragging");
  clearDragTarget();
  draggedProviderId = null;
  draggedProviderNode = null;
}

function dropTabDrag(event, id, onReorder) {
  if (!onReorder) return;
  if (event && event.preventDefault) event.preventDefault();
  var sourceId = draggedProviderId;
  if (!sourceId && event && event.dataTransfer && event.dataTransfer.getData) {
    try { sourceId = event.dataTransfer.getData("text/plain"); } catch (_err) {}
  }
  finishTabDrag();
  if (sourceId && sourceId !== id) onReorder(sourceId, id);
}

function endTabDrag() {
  finishTabDrag();
}

function refocusProviderTab(providerId, tabStripRef) {
  if (typeof document === "undefined") return;
  var focus = function () {
    var strip = tabStripRef && tabStripRef.current;
    var buttons = strip && strip.querySelectorAll
      ? strip.querySelectorAll("[data-provider]")
      : document.querySelectorAll(".provider-usage-tabs [data-provider]");
    for (var i = 0; i < buttons.length; i++) {
      if (buttons[i].getAttribute && buttons[i].getAttribute("data-provider") === providerId && buttons[i].focus) {
        buttons[i].focus();
        return;
      }
    }
  };
  // Let React finish moving the keyed button before restoring its focus.
  if (typeof Promise === "function") Promise.resolve().then(focus);
  else setTimeout(focus, 0);
}

function tabStrip(host, providers, selectedProvider, onSelect, showPercentage, translation, onReorder, tabStripRef) {
  var h = host.jsx;
  var active = providers.findIndex(function (provider) { return provider.provider === selectedProvider; });
  return h(
    "div",
    {
      className: "provider-usage-tabs", role: "group", "aria-label": "Usage providers",
      "data-count": providers.length,
      ref: function (node) {
        if (!tabStripRef) return;
        if (typeof tabStripRef === "function") tabStripRef(node);
        else tabStripRef.current = node;
      },
    },
    providers.map(function (p, i) {
      var isActive = i === active;
      var label = providerLabel(p.provider);
      var text = providerShort(p.provider);
      var detail = null;
      // A balance that cannot be spent is flagged even when tabs show names.
      if (showPercentage || p.balance) {
        detail = statusMeterDetail(p, true, translation);
        if (showPercentage) text = detail.compactText || (p.provider === "antigravity" ? "" : "—");
        label += " · " + (detail.partialDescription || (detail.window || detail.balance ? detail.used : p.provider === "omp" ? "No current percentage" : "Usage unavailable"));
      }
      var props = {
        key: p.provider,
        type: "button",
        title: onReorder ? label + " · Drag to reorder" : label,
        "aria-pressed": isActive,
        "aria-label": label,
        "data-provider": p.provider,
        onClick: function () { onSelect(p.provider); },
        style: {
          display: "inline-flex",
          alignItems: "center",
          gap: "5px",
          padding: "3px 6px",
          border: "none",
          borderRadius: "7px",
          whiteSpace: "nowrap",
          fontSize: "11px",
          fontWeight: isActive ? 600 : 500,
          background: isActive ? COLOR.accentBg : "transparent",
          color: isActive ? COLOR.accent : "inherit",
          opacity: 1,
        },
      };
      if (onReorder) {
        props.draggable = true;
        props.onDragStart = function (event) { startTabDrag(event, p.provider); };
        props.onDragOver = function (event) { overTabDrag(event, p.provider, onReorder); };
        props.onDragLeave = leaveTabDrag;
        props.onDrop = function (event) { dropTabDrag(event, p.provider, onReorder); };
        props.onDragEnd = endTabDrag;
        props.onKeyDown = function (event) {
          if (!event.altKey || (event.key !== "ArrowLeft" && event.key !== "ArrowRight")) return;
          if (event.preventDefault) event.preventDefault();
          if (event.stopPropagation) event.stopPropagation();
          var neighbor = providers[i + (event.key === "ArrowLeft" ? -1 : 1)];
          if (!neighbor) return;
          onReorder(p.provider, neighbor.provider);
          refocusProviderTab(p.provider, tabStripRef);
        };
      }
      return h(
        "button",
        props,
        providerIcon(h, p.provider, 13, undefined, p.balance),
        text ? h("span", { style: detail && detail.problem ? { color: COLOR.problem } : { opacity: isActive ? 1 : 0.62 } }, text) : null,
      );
    }),
  );
}

// ---- the panel body (tabs + selected provider) ----------------------------
// codexbarProblem condenses a failed codexbar install into one explanatory line
// for the hover panel: the backend's hint when it produced one (it names the
// fix), else the raw error. "" when codexbar is fine.
function codexbarProblem(st) {
  if (!st || st.installed !== false) return "";
  return st.hint || st.error || "";
}

function panelBody(host, state, savedProvider, selectProvider, reload, translation, options) {
  options = options || {};
  var h = host.jsx;
  var ui = host.ui;
  var wrap = function (body) {
    return h("div", { style: { display: "flex", flexDirection: "column", gap: "12px", minWidth: 0 } }, body);
  };

  if (state.loading && !state.data) {
    return wrap(h("div", { style: { fontSize: "12px", opacity: 0.7, display: "inline-flex", alignItems: "center", gap: "6px", padding: "4px 0" } }, ui.Spinner ? h(ui.Spinner, { style: { width: "13px", height: "13px" } }) : null, "Loading usage…"));
  }
  if (state.error && !state.data) return wrap(h("div", { style: { fontSize: "12px", opacity: 0.8 } }, "Couldn't load usage: " + state.error));
  var d = state.data;
  if (!d) return wrap(h("div", { style: { fontSize: "12px", opacity: 0.7 } }, "Hover to load provider usage"));

  var providers = d.providers || [];
  if (d.opencode_accounts && !providerByName(providers, "opencodego")) {
    providers = providers.concat([{ provider: "opencodego", detail: d.opencode_accounts.pending ? "Checking quota…" : "Quota unavailable. Refresh to retry." }]);
  }
  if (!providers.length) {
    var broken = d.codexbar && d.codexbar.installed === false;
    var msg = broken
      ? "codexbar isn't available — see Settings → Plugins → Provider Usage."
      : "No provider usage yet. Sign in to an agent CLI (Claude, Codex, …) on this machine.";
    return wrap(
      h(
        "div",
        { style: { display: "flex", flexDirection: "column", gap: "6px" } },
        h("div", { style: { fontSize: "12px", opacity: 0.75, lineHeight: 1.4 } }, msg),
        // The same reason the Settings card shows, so a hover explains itself
        // without a trip to Settings.
        broken && codexbarProblem(d.codexbar)
          ? h(
              "div",
              { style: { fontSize: "11px", opacity: 0.6, lineHeight: 1.4 } },
              codexbarProblem(d.codexbar),
            )
          : null,
      ),
    );
  }

  var orderedProviders = orderProviders(providers, options.providerOrder);
  var p = topBarSelectedProvider(orderedProviders, savedProvider);
  function reorderProviders(sourceId, targetId) {
    if (!options.saveProviderOrder) return;
    var visibleIds = orderedProviders.map(function (provider) { return provider.provider; });
    options.saveProviderOrder(reorderProviderPreference(options.providerOrder || [], visibleIds, sourceId, targetId));
  }
  return wrap(
    h(
      "div",
      { style: { display: "flex", flexDirection: "column", gap: "12px", minWidth: 0 } },
      state.error ? h("div", { role: "alert", style: { fontSize: "11px", color: COLOR.high } }, "Showing earlier usage: " + state.error) : null,
      orderedProviders.length > 1 ? tabStrip(host, orderedProviders, p.provider, selectProvider, d.tab_percentage, translation, options.saveProviderOrder ? reorderProviders : undefined, options.tabStripRef) : null,
      providerPanel(host, withRingColors(p, d.top_bar_mode, d.warn_threshold, d.high_threshold), d.warn_threshold, d.high_threshold, d.generated_at, reload, translation, d.opencode_accounts, state.loading, state.error || (d.unavailable || []).some(function (failure) { return failure.provider === p.provider; }) ? "Refresh failed. Try again." : state.refreshed ? "Refresh complete" : null),
    ),
  );
}

// ---- the shared and chat top-bar component -------------------------------------------
// Self-contained hover panel: its own open state and a position:fixed panel
// (anchored to the trigger's rect) so it works regardless of whether the slot
// sits inside a Radix TooltipProvider, and escapes any overflow clipping on the
// top bar. Clicking the gauge also toggles it.
var PANEL_WIDTH = 272;
// Horizontal card padding (14px each side), border (1px each side) and a
// little tolerance for subpixel text measurement so the last tab never wraps.
var PANEL_HORIZONTAL_CHROME = 32;
var PROVIDER_TAB_GAP = 3;

function usagePanelWidth(tabContentWidth, viewportWidth) {
  var maxWidth = Math.max(120, (viewportWidth || 0) - 16);
  return Math.min(maxWidth, Math.max(PANEL_WIDTH, (tabContentWidth || 0) + PANEL_HORIZONTAL_CHROME));
}

function measureTabStripWidth(node) {
  if (!node || !node.children || !node.children.length) return 0;
  var total = 0;
  var count = 0;
  for (var i = 0; i < node.children.length; i++) {
    var child = node.children[i];
    var width = 0;
    if (child && typeof child.getBoundingClientRect === "function") width = child.getBoundingClientRect().width || 0;
    if (!width && child) width = child.offsetWidth || 0;
    if (!width) return 0;
    total += width;
    count++;
  }
  return total ? total + Math.max(0, count - 1) * PROVIDER_TAB_GAP : 0;
}

function useUsagePanelWidth(React, open, data, selectedProvider) {
  var widthHook = React.useState(PANEL_WIDTH);
  var width = widthHook[0];
  var setWidth = widthHook[1];
  var tabStripRef = React.useRef(null);
  var layoutEffect = React.useLayoutEffect || React.useEffect;
  layoutEffect(function () {
    if (!open) return;
    var measured = measureTabStripWidth(tabStripRef.current);
    var next = usagePanelWidth(measured, window.innerWidth);
    if (next !== width) setWidth(next);
  }, [open, data, selectedProvider, width]);
  return [width, tabStripRef];
}

function usagePopoverPosition(rect, viewportWidth, viewportHeight, placement, width) {
  var panelWidth = typeof width === "number" && isFinite(width) && width > 0 ? width : PANEL_WIDTH;
  panelWidth = Math.min(panelWidth, Math.max(120, viewportWidth - 16));
  var left = Math.max(8, Math.min(rect.right - panelWidth, viewportWidth - panelWidth - 8));
  if (placement === "above") {
    return { bottom: Math.max(0, viewportHeight - rect.top), left: left };
  }
  return { top: rect.bottom, left: left };
}

function useUsageSnapshot(host, retryOnStartup) {
  var React = host.React;
  var result = React.useState({ loading: false, data: null, error: null });
  var state = result[0];
  var setState = result[1];
  var generation = React.useRef(0);
  var fetching = React.useRef(false);
  useUsageExpiry(React, state.data);

  function load(options) {
    options = options || {};
    if (switchingOpenCode || (fetching.current && !options.refresh)) return;
    var request = ++generation.current;
    fetching.current = true;
    if (!options.silent) {
      setState(function (current) { return { loading: true, data: current.data, error: null }; });
    }
    host.api.fetch("webhooks/providers" + (options.refresh ? "?refresh=1" : ""))
      .then(function (response) {
        if (response.ok === false) throw new Error("Request failed (" + response.status + ")");
        return response.json();
      })
      .then(function (data) {
        if (generation.current !== request) return;
        fetching.current = false;
        if (options.switchError && data.opencode_accounts) data.opencode_accounts.switchError = options.switchError;
        setState({ loading: false, data: data, error: null, refreshed: !!options.refresh });
      })
      .catch(function (error) {
        if (generation.current !== request) return;
        fetching.current = false;
        if (!options.silent) setState(function (current) {
          var data = current.data;
          if (data && data.opencode_accounts && data.opencode_accounts.pending) {
            data = Object.assign({}, data, {
              opencode_accounts: Object.assign({}, data.opencode_accounts, { pending: false }),
            });
          }
          return { loading: false, data: data, error: String(error && error.message || error) };
        });
      });
  }

  React.useEffect(function () {
    load();
    return function () { generation.current++; fetching.current = false; };
  }, []);
  useOpenCodeUpdates(React, setState, function () { generation.current++; fetching.current = false; }, function (error) {
    load({ refresh: !!error, switchError: error });
  });
  var delay = retryOnStartup ? statusRefreshDelay(state.data) : AUTO_REFRESH_MS;
  React.useEffect(function () {
    var timer = setInterval(function () { load({ silent: true }); }, delay);
    return function () { clearInterval(timer); };
  }, [delay]);

  return [state, load];
}

function makeTopBarStatus(host) {
  var React = host.React;
  var h = host.jsx;
  var ui = host.ui;

  return function TopBarUsage(props) {
    var ctx = (props && props.slotProps) || {};
    var mobileMenu = ctx.presentation === "mobile";
    var hasSettingsMenu = !mobileMenu && ui.Popover && ui.PopoverAnchor && ui.PopoverContent;
    var translation = usePluginTranslation(host);
    var snapshot = useUsageSnapshot(host, false);
    var state = snapshot[0];
    var load = snapshot[1];
    var shown = useShownProvider(React, host, state.data, ctx);
    var selectedProvider = shown[0];
    var selectProvider = shown[1];
    var openHook = React.useState(false);
    var open = openHook[0];
    var setOpen = openHook[1];
    var settingsHook = React.useState(false);
    var settingsOpen = settingsHook[0];
    var setSettingsOpen = settingsHook[1];
    var panelSize = useUsagePanelWidth(React, open, state.data, selectedProvider);
    var panelWidth = panelSize[0];
    var tabStripRef = panelSize[1];
    var providerOrderHook = useTopBarProviderOrderPreference(React);
    var providerOrder = providerOrderHook[0];
    var saveProviderOrder = providerOrderHook[1];
    var posHook = React.useState({ top: 0, left: 0 });
    var pos = posHook[0];
    var setPos = posHook[1];
    var wrapRef = React.useRef(null);
    var settingsLinkRef = React.useRef(null);
    var triggerRect = React.useRef(null);
    var closeTimer = React.useRef(null);
    var layoutEffect = React.useLayoutEffect || React.useEffect;
    React.useEffect(function () { return cancelClose; }, []);
    layoutEffect(function () {
      if (!open || !triggerRect.current) return;
      setPos(usagePopoverPosition(triggerRect.current, window.innerWidth, window.innerHeight, "below", panelWidth));
    }, [panelWidth, open]);

    function reposition() {
      var el = wrapRef.current;
      if (!el || !el.getBoundingClientRect) return;
      var r = el.getBoundingClientRect();
      triggerRect.current = r;
      // No vertical gap: the fixed container starts at the trigger's bottom and
      // bridges to the card with transparent padding, so the mouse never leaves
      // the hover area on the way down.
      setPos(usagePopoverPosition(r, window.innerWidth, window.innerHeight, "below", panelWidth));
    }
    function cancelClose() { if (closeTimer.current) { clearTimeout(closeTimer.current); closeTimer.current = null; } }
    function openNow() { if (settingsOpen) return; cancelClose(); reposition(); setOpen(true); if (!state.data) load(); }
    function scheduleClose() { cancelClose(); closeTimer.current = setTimeout(function () { setOpen(false); }, 260); }
    function openSettingsMenu(event) {
      event.preventDefault();
      cancelClose();
      setOpen(false);
      setSettingsOpen(true);
    }

    var d = state.data;
    var selected = topBarSelectedProvider(orderProviders(d && d.providers, providerOrder), selectedProvider);
    var detail = statusMeterDetail(selected, true, translation);
    var warning = toolbarQuotaWarning(selected, detail, d && d.warn_threshold);
    var actionText = detail.compactText;
    var actionIcon = selected
      ? providerIcon(h, selected.provider, 14, undefined, selected.balance)
      : gaugeIcon(h, 14);
    var actionLabel = translatedText(translation, "providerUsage", "Provider usage");
    var actionDescription = detail.partialDescription || (actionText === detail.problem ? "" : actionText);
    var topBar = topBarParts(d && d.top_bar_mode);
    var limits = (topBar.rings || topBar.percentages) && detail.limits || [];
    if (limits.length) {
      actionDescription = topLimits(limits, topBar.percentages ? 3 : 2).map(function (limit) {
        return (limit.label ? limit.label + " " : "") + fmtPct(limit.utilization_pct);
      }).join(" · ");
    }
    // A warning already names the provider.
    if (detail.balance && !warning) actionLabel += " · " + providerLabel(selected.provider);
    if (actionDescription) actionLabel += " · " + actionDescription;
    if (warning) actionLabel += " · " + warning.text;
    var trigger;
    var triggerProps = {
      id: "provider-usage-topbar",
      "aria-expanded": open || settingsOpen,
      "aria-haspopup": hasSettingsMenu ? "dialog" : undefined,
      onFocus: mobileMenu ? undefined : openNow,
      onClick: function () { if (open) { setOpen(false); } else { openNow(); } },
    };

    if (limits.length) {
      // Action takes one small icon and plain text in one tone, so it cannot show
      // several limits. Hosts with Action size their Button for every top bar.
      trigger = h(ui.Button, Object.assign({
        type: "button",
        variant: "outline",
        className: "min-w-0 max-w-full gap-1.5 px-2 text-xs font-medium",
        "aria-label": actionLabel,
      }, typeof ui.Action === "function" ? null : {
        size: "sm",
        "data-provider-usage-legacy": "true",
        "data-provider-usage-mode": "pill",
      }, triggerProps),
        providerIcon(h, selected.provider, 16), // the size Action gives its icon
        topBar.rings ? limitRings(h, limits, d.warn_threshold, d.high_threshold) : null,
        topBar.percentages ? limitPercentages(h, limits, d.warn_threshold, d.high_threshold) : null,
      );
    } else if (typeof ui.Action === "function") {
      trigger = h(ui.Action, Object.assign({
        label: actionLabel,
        icon: actionIcon,
        text: actionText,
        tone: warning ? warning.tone : undefined,
        tooltip: "",
      }, triggerProps));
    } else {
      var textStyle = warning && { color: detail.problem ? COLOR.problem : warning.tone === "danger" ? COLOR.high : COLOR.warn };
      trigger = h(
        ui.Button,
        Object.assign({
          "data-provider-usage-legacy": "true",
          "data-provider-usage-mode": actionText ? "pill" : "icon",
          type: "button",
          variant: "outline",
          size: "sm",
          className: (actionText ? "h-6 min-w-0 max-w-full gap-1.5 px-2 " : "h-6 w-6 px-0 ") + "rounded-md text-xs font-medium text-muted-foreground hover:text-foreground",
          "aria-label": actionLabel,
        }, triggerProps),
        actionIcon,
        actionText ? h("span", { className: "truncate", style: textStyle }, actionText) : null,
      );
    }

    if (hasSettingsMenu) {
      var settingsPath = "/settings/plugins/kandev-provider-usage";
      var settingsLabel = translatedText(translation, "pluginSettings");
      trigger = h(ui.Popover, { open: settingsOpen, onOpenChange: setSettingsOpen },
        h(ui.PopoverAnchor, { asChild: true },
          h("span", {
            style: { display: "inline-flex" },
            onContextMenu: openSettingsMenu,
            onKeyDown: function (event) {
              if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) openSettingsMenu(event);
            },
          }, trigger),
        ),
        h(ui.PopoverContent, {
          align: "end",
          className: "w-auto p-1",
          "aria-label": settingsLabel,
          onOpenAutoFocus: function (event) {
            if (!settingsLinkRef.current) return;
            event.preventDefault();
            settingsLinkRef.current.focus();
          },
          onEscapeKeyDown: function () {
            var button = wrapRef.current && wrapRef.current.querySelector("#provider-usage-topbar");
            if (button) button.focus();
          },
        }, h("a", {
          ref: settingsLinkRef,
          href: settingsPath,
          className: "block rounded-sm px-2 py-1.5 text-sm hover:bg-accent focus-visible:bg-accent",
          onClick: function (event) {
            setSettingsOpen(false);
            if (typeof host.navigate !== "function" || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
            event.preventDefault();
            host.navigate(settingsPath);
          },
        }, settingsLabel)),
      );
    }

    var mobilePanelMaxWidth = Math.max(120, window.innerWidth - 32);
    var panelMaxWidth = mobileMenu ? mobilePanelMaxWidth : Math.max(120, window.innerWidth - 16);
    var cardWidth = Math.min(panelWidth, panelMaxWidth);
    return h(
      "div",
      {
        ref: wrapRef,
        className: mobileMenu ? "provider-usage-menu" : undefined,
        style: mobileMenu
          ? { display: "inline-flex", flexDirection: "column", maxWidth: mobilePanelMaxWidth + "px", width: open ? "max-content" : undefined }
          : { display: "inline-flex" },
        onMouseEnter: mobileMenu ? undefined : openNow,
        onMouseLeave: mobileMenu ? undefined : scheduleClose,
      },
      trigger,
      open
        ? h(
            "div",
            {
              "data-provider-usage-panel": "true",
              onMouseEnter: mobileMenu ? undefined : cancelClose,
              onMouseLeave: mobileMenu ? undefined : scheduleClose,
              // Stay inside the mobile menu's scroll/focus containment; its drawer is transformed.
              style: mobileMenu ? { paddingTop: "8px" } : { position: "fixed", top: pos.top + "px", left: pos.left + "px", zIndex: 9999, paddingTop: "8px" },
            },
            h(
              ui.Card,
              { style: {
                boxSizing: "border-box",
                width: cardWidth + "px",
                maxWidth: panelMaxWidth + "px",
                padding: "13px 14px",
                maxHeight: Math.max(120, window.innerHeight - pos.top - 24) + "px",
                overflowY: "auto",
                boxShadow: "0 10px 28px rgba(15,20,40,0.20)",
              } },
              panelBody(host, state, selectedProvider, selectProvider, function () { load({ refresh: true }); }, translation, {
                providerOrder: providerOrder,
                saveProviderOrder: saveProviderOrder,
                tabStripRef: tabStripRef,
              }),
            ),
          )
        : null,
    );
  };
}

function providerByName(providers, name) {
  var list = providers || [];
  for (var i = 0; i < list.length; i++) if (list[i].provider === name) return list[i];
  return null;
}

// statusMeterProviders follows the existing pill configuration so the optional
// status-surface contribution never introduces a second provider picker.
function statusMeterProviders(data, savedProvider) {
  var ids = (data && data.status_bar_providers) || [];
  var providers = (data && data.providers) || [];
  var selected = topBarSelectedProvider(providers, savedProvider);
  if (!ids.length) return selected ? [selected] : [];
  if (ids.indexOf("all") >= 0) return providers;
  var out = [];
  ids.forEach(function (id) {
    var usage = id === "current" ? selected : providerByName(providers, id);
    if (usage && out.indexOf(usage) < 0) out.push(usage);
  });
  return out;
}

// ---- optional global app-status-bar contribution --------------------------
// The host renders one of two presentations: a 24px desktop/tablet bar or a
// phone drawer. The preferred provider comes from the same saved selection
// as the popover.
function statusMeterTitle(usage, detail) {
  var bits = [providerLabel(usage.provider)];
  if (usage.detail) bits.push(usage.detail);
  if (detail.partialDescription) bits.push(detail.partialDescription);
  if (detail.balance) bits.push(detail.compactText, detail.remaining);
  if (detail.window) {
    bits.push(detail.label + " · " + detail.used);
    bits.push(detail.remaining);
    if (detail.reset) bits.push(detail.reset);
  }
  return bits.join(" · ");
}

function statusMeterTrack(h, detail, warn, high) {
  return h(
    "span",
    {
      "aria-hidden": "true",
      className: "block min-w-0 flex-1 overflow-hidden rounded-full bg-muted",
      style: { height: "3px" },
    },
    h("span", {
      style: {
        display: "block",
        width: detail.pct + "%",
        height: "100%",
        borderRadius: "9999px",
        background: tierColor(detail.reached ? 100 : detail.pct, warn, high),
        transition: "width 240ms ease",
      },
    }),
  );
}

function statusMeterBarItem(host, usage, warn, high, density, mode, translation, besideBalance) {
  var h = host.jsx;
  var isAntigravity = usage.provider === "antigravity";
  var detail = statusMeterDetail(usage, isAntigravity, translation);
  var full = density !== "compact";
  var parts = statusBarParts(mode);
  var partial = Boolean(detail.partialDescription);
  var iconOnly = isAntigravity && !detail.compactText;
  var meterWidth = full ? "170px" : "96px";
  var percentageMaxWidth = detail.balance ? "none" : full ? "126px" : "54px";
  var fixedWidth = parts.meter && !detail.balance;
  var showName = full && !iconOnly;
  var showTrack = parts.meter && detail.window && !partial;
  var showText = !iconOnly && (parts.percentage || detail.balance || (parts.meter && partial));
  var showReset = full && detail.reset && !partial;
  // An amount cannot shrink, so an equal share would let it cover the next item.
  // A quota beside it is a grid whose minimum is its icon and percentage as
  // rendered; the name, meter and reset collapse first. Alone, a meter keeps 40px.
  var columns = besideBalance && !detail.balance ? ["max-content", showName && "minmax(0,max-content)",
    showTrack && (showText ? "minmax(0,1fr)" : "minmax(40px,1fr)"), showText && "max-content",
    showReset && "minmax(0,max-content)"].filter(Boolean).join(" ") : undefined;
  var title = statusMeterTitle(usage, detail);
  return h(
    "div",
    {
      key: usage.provider,
      role: "group",
      "aria-label": title,
      draggable: false,
      className: "flex h-full min-w-0 flex-1 items-center gap-1 text-muted-foreground",
      style: {
        width: fixedWidth ? meterWidth : "auto",
        maxWidth: fixedWidth ? meterWidth : percentageMaxWidth,
        display: columns && "grid",
        gridTemplateColumns: columns,
        minWidth: columns ? "min-content" : 0,
        flex: detail.balance ? "0 0 auto" : undefined,
        userSelect: "none",
        WebkitUserSelect: "none",
        cursor: "default",
      },
    },
    providerIcon(h, usage.provider, 13, providerLabel(usage.provider), besideBalance),
    showName
      ? h(
          "span",
          { className: "min-w-0 truncate text-[11px] font-medium text-foreground/90" },
          providerShort(usage.provider),
        )
      : null,
    showTrack ? statusMeterTrack(h, detail, warn, high) : null,
    showText
      ? h(
          "span",
          {
            className:
              "inline-flex h-full shrink-0 items-center text-[11px] font-medium leading-none tabular-nums text-foreground/90",
            style: {
              display: "inline-flex",
              alignItems: "center",
              alignSelf: "stretch",
              lineHeight: 1,
              whiteSpace: "nowrap",
              color: detail.problem ? COLOR.problem : undefined,
            },
          },
          detail.compactText || "—",
        )
      : null,
    showReset
      ? h(
          "span",
          {
            className:
              "inline-flex h-full shrink-0 items-center text-[11px] font-medium leading-none tabular-nums text-muted-foreground",
            style: {
              display: "inline-flex",
              alignItems: "center",
              alignSelf: "stretch",
              lineHeight: 1,
              overflow: "hidden",
              textOverflow: "ellipsis",
              whiteSpace: "nowrap",
              maxWidth: "52px",
            },
          },
          detail.reset.replace(/^resets in\s*/i, ""),
        )
      : null,
  );
}

function statusMeterBar(host, data, ctx, mode, savedProvider, translation) {
  var h = host.jsx;
  var providers = statusMeterProviders(data, savedProvider);
  if (!providers.length) return null;
  var hasBalance = providers.some(function (usage) { return usage.balance; });
  var style = { userSelect: "none", WebkitUserSelect: "none" };
  // Providers that do not fit wrap out of sight, so no amount is cut short.
  if (hasBalance) Object.assign(style, { flexWrap: "wrap", alignContent: "flex-start", rowGap: "24px" });
  return h(
    "div",
    {
      className: "flex h-full min-w-0 max-w-full items-center gap-1 overflow-hidden text-muted-foreground",
      "data-provider-usage-balances": hasBalance || undefined,
      style: style,
    },
    // The host keeps status items at full width and clips the group, so the bar
    // would never learn that it does not fit.
    hasBalance ? h("style", null, "[data-status-item-id]:has([data-provider-usage-balances]){flex-shrink:1}") : null,
    providers.map(function (usage) {
      return statusMeterBarItem(host, usage, data.warn_threshold, data.high_threshold, ctx.density, mode, translation, hasBalance);
    }),
  );
}

function statusMeterDrawerRow(host, usage, warn, high, translation) {
  var h = host.jsx;
  var detail = statusMeterDetail(usage, false, translation);
  var title = statusMeterTitle(usage, detail);
  var quotaGroups = usage.antigravity_quota_groups;
  var credits = usage.provider === "copilot" && usage.copilot_credits;
  var hasCreditUsage = credits && typeof credits.used === "number" && isFinite(credits.used) && credits.used >= 0;
  var usageText = detail.balance ? detail.remaining : detail.window ? detail.used + " · " + detail.remaining
    : hasCreditUsage ? "AI credit usage" : usage.detail || (usage.provider === "omp" ? "" : "Usage unavailable"); // omp's accounts follow below
  return h(
    "div",
    {
      key: usage.provider,
      role: "group",
      "aria-label": title,
      className: "flex w-full min-w-0 items-start gap-3",
      style: { minHeight: "44px", userSelect: "none", WebkitUserSelect: "none" },
    },
    providerIcon(h, usage.provider, 18, providerLabel(usage.provider), usage.balance),
    h(
      "div",
      { className: "flex min-w-0 flex-1 flex-col gap-1" },
      h(
        "div",
        { className: "flex min-w-0 items-baseline justify-between gap-3" },
        h("span", { className: "min-w-0 truncate text-sm font-medium text-foreground" }, providerLabel(usage.provider)),
        (detail.window || detail.balance) && !quotaGroups
          ? h("span", { className: "shrink-0 text-right text-xs font-medium tabular-nums text-foreground", style: { color: detail.problem ? COLOR.problem : undefined, maxWidth: "70%", overflowWrap: "anywhere" } }, detail.compactText)
          : null,
      ),
      cursorTeamLabel(h, usage),
      quotaGroups || !usageText ? null : h(
        "div",
        // A balance has no other place in the drawer for its breakdown.
        { className: "min-w-0 text-xs text-muted-foreground" + (detail.balance ? "" : " truncate"), style: detail.balance ? { overflowWrap: "anywhere" } : undefined },
        usageText + (detail.reset ? " · " + detail.reset : ""),
      ),
      quotaGroups || usage.provider === "cursor" || usage.provider === "omp" ? h("div", { style: { display: "flex", flexDirection: "column", gap: "13px", marginTop: "8px" } }, providerWindows(h, usage, warn, high, translation))
        : detail.window && !detail.window.display_allowance ? statusMeterTrack(h, detail, warn, high) : null,
      ompWarning(h, usage),
      usage.provider === "codex" && detail.window && paceText(detail.window.pace)
        ? h("div", { style: { fontSize: "11px", color: "var(--muted-foreground)", fontVariantNumeric: "tabular-nums" } }, paceText(detail.window.pace)) : null,
      resetCreditsPanel(h, usage),
      copilotCreditsPanel(h, usage, warn, high),
      cursorExtrasPanel(h, usage, translation),
    ),
  );
}

function statusMeterDrawer(host, data, savedProvider, translation) {
  var h = host.jsx;
  var providers = statusMeterProviders(data, savedProvider);
  if (!providers.length) return null;
  return h(
    "section",
    { className: "flex w-full min-w-0 flex-col", "aria-label": "Provider usage" },
    h("div", { className: "pb-1 text-xs font-medium text-muted-foreground" }, "Provider usage"),
    providers.map(function (usage) {
      return statusMeterDrawerRow(host, usage, data.warn_threshold, data.high_threshold, translation);
    }),
  );
}

function makeAppStatusBarUsage(host) {
  var React = host.React;
  var h = host.jsx;
  var ui = host.ui;

  return function AppStatusBarUsage(props) {
    var ctx = (props && props.slotProps) || {};
    var translation = usePluginTranslation(host);
    var snapshot = useUsageSnapshot(host, true);
    var state = snapshot[0];
    var load = snapshot[1];
    var shown = useShownProvider(React, host, state.data, ctx);
    var selectedProvider = shown[0];
    var selectProvider = shown[1];
    var openHook = React.useState(false);
    var open = openHook[0];
    var setOpen = openHook[1];
    var panelSize = useUsagePanelWidth(React, open, state.data, selectedProvider);
    var panelWidth = panelSize[0];
    var tabStripRef = panelSize[1];
    var providerOrderHook = useTopBarProviderOrderPreference(React);
    var providerOrder = providerOrderHook[0];
    var saveProviderOrder = providerOrderHook[1];
    var posHook = React.useState({ bottom: 0, left: 0 });
    var pos = posHook[0];
    var setPos = posHook[1];
    var triggerRef = React.useRef(null);
    var closeTimer = React.useRef(null);

    var data = state.data;
    var mode = statusBarMode(data && data.status_bar_mode);
    var layoutEffect = React.useLayoutEffect || React.useEffect;
    React.useEffect(function () { return cancelClose; }, []);
    layoutEffect(function () {
      if (!open) return;
      var el = triggerRef.current;
      if (!el || !el.getBoundingClientRect) return;
      setPos(usagePopoverPosition(el.getBoundingClientRect(), window.innerWidth, window.innerHeight, "above", panelWidth));
    }, [panelWidth, open]);

    function cancelClose() {
      if (!closeTimer.current) return;
      clearTimeout(closeTimer.current);
      closeTimer.current = null;
    }

    function reposition() {
      var el = triggerRef.current;
      if (!el || !el.getBoundingClientRect) return;
      setPos(usagePopoverPosition(el.getBoundingClientRect(), window.innerWidth, window.innerHeight, "above", panelWidth));
    }

    function openNow() {
      cancelClose();
      reposition();
      setOpen(true);
    }

    function scheduleClose() {
      cancelClose();
      closeTimer.current = setTimeout(function () { setOpen(false); }, 260);
    }

    if (mode === "off" || !data) return null;
    if (ctx.presentation === "mobile-drawer") return statusMeterDrawer(host, data, selectedProvider, translation);

    var bar = statusMeterBar(host, data, ctx, mode, selectedProvider, translation);
    if (!bar) return null;
    return h(
      "div",
      {
        className: "inline-flex h-full min-w-0",
        onMouseEnter: openNow,
        onMouseLeave: scheduleClose,
      },
      h(
        "div",
        {
          ref: triggerRef,
          role: "button",
          tabIndex: 0,
          "aria-label": "Provider usage details",
          "aria-haspopup": "dialog",
          "aria-expanded": open,
          className: "inline-flex h-full min-w-0 items-center outline-none focus-visible:ring-1 focus-visible:ring-ring",
          onFocus: openNow,
          onClick: function () { if (open) setOpen(false); else openNow(); },
          onKeyDown: function (event) {
            if (event.key === "Escape") setOpen(false);
            if (event.key === "Enter" || event.key === " ") {
              event.preventDefault();
              if (open) setOpen(false); else openNow();
            }
          },
        },
        bar,
      ),
      open
        ? h(
            "div",
            {
              role: "dialog",
              "aria-label": "Provider usage",
              "data-provider-usage-popover": "status-bar",
              onMouseEnter: cancelClose,
              onMouseLeave: scheduleClose,
              onFocus: cancelClose,
              style: {
                position: "fixed",
                bottom: pos.bottom + "px",
                left: pos.left + "px",
                zIndex: 9999,
                paddingBottom: "8px",
              },
            },
            h(
              ui.Card,
              { style: {
                boxSizing: "border-box",
                width: panelWidth + "px",
                maxWidth: Math.max(120, window.innerWidth - 16) + "px",
                padding: "13px 14px",
                maxHeight: Math.max(120, window.innerHeight - pos.bottom - 24) + "px",
                overflowY: "auto",
                boxShadow: "0 10px 28px rgba(15,20,40,0.20)",
              } },
              panelBody(host, state, selectedProvider, selectProvider, function () { load({ refresh: true }); }, translation, {
                providerOrder: providerOrder,
                saveProviderOrder: saveProviderOrder,
                tabStripRef: tabStripRef,
              }),
            ),
          )
        : null,
    );
  };
}

// ---- the plugin-settings status card --------------------------------------
// Renders inline on Settings → Plugins → Provider Usage (host "plugin-settings"
// slot) so the operator can tell at a glance whether the codexbar CLI resolved
// and whether the Augment API is reachable. Everything comes from the warm
// "providers" snapshot — codexbar install status plus per-provider errors
// (Augment included) — so no extra backend endpoint is needed.

// Health uses a muted green / coral pair (never a hard red), matching the calm
// palette used by the usage bars.
var OK_COLOR = "#5aa86f";
// Compact "source: X" label for the codexbar row (how the CLI resolved).
var SOURCE_LABEL = { settings: "settings", path: "PATH", download: "download" };

function healthGlyph(h, ok) {
  var common = {
    width: 12,
    height: 12,
    viewBox: "0 0 24 24",
    fill: "none",
    stroke: "currentColor",
    strokeWidth: 3,
    strokeLinecap: "round",
    strokeLinejoin: "round",
    "aria-hidden": "true",
  };
  return ok
    ? h("svg", common, h("path", { d: "M20 6 L9 17 L4 12" }))
    : h("svg", common, h("path", { d: "M6 6 L18 18" }), h("path", { d: "M18 6 L6 18" }));
}

// statusIcon: a bordered circle with a check (ok) or cross (bad), tinted by health.
function statusIcon(h, ok) {
  var color = ok ? OK_COLOR : COLOR.high;
  return h(
    "span",
    {
      "aria-hidden": "true",
      style: {
        width: "22px",
        height: "22px",
        borderRadius: "9999px",
        flex: "0 0 auto",
        display: "inline-flex",
        alignItems: "center",
        justifyContent: "center",
        border: "1.5px solid " + color,
        background: ok ? "rgba(90,168,111,0.12)" : "rgba(217,123,108,0.12)",
        color: color,
      },
    },
    healthGlyph(h, ok),
  );
}

// statusBadge: the right-aligned outlined pill ("working" / "success" / "missing" / "error").
function statusBadge(h, ok, label) {
  var color = ok ? OK_COLOR : COLOR.high;
  return h(
    "span",
    {
      style: {
        fontSize: "11px",
        fontWeight: 600,
        padding: "2px 9px",
        borderRadius: "9999px",
        whiteSpace: "nowrap",
        flex: "0 0 auto",
        color: color,
        border: "1px solid " + (ok ? "rgba(90,168,111,0.5)" : "rgba(217,123,108,0.5)"),
        background: ok ? "rgba(90,168,111,0.10)" : "rgba(217,123,108,0.10)",
      },
    },
    label,
  );
}

// detailLine: one mono line of machine detail (a resolved path, a raw error).
function detailLine(h, text, key) {
  return h(
    "div",
    {
      key: key,
      style: {
        fontSize: "11.5px",
        opacity: 0.55,
        fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
        wordBreak: "break-word",
      },
    },
    text,
  );
}

// statusRow: icon · (title + mono detail lines + prose hint) · badge.
// opts = { ok, title, detail (string | string[]), hint, badge }. The hint is the
// operator's next step, so it stays prose — not monospace, not truncated.
function statusRow(h, opts) {
  var details = opts.detail == null ? [] : [].concat(opts.detail).filter(Boolean);
  return h(
    "div",
    { style: { display: "flex", alignItems: "flex-start", gap: "11px" } },
    h("div", { style: { paddingTop: "1px" } }, statusIcon(h, opts.ok)),
    h(
      "div",
      { style: { display: "flex", flexDirection: "column", gap: "2px", minWidth: 0, flex: "1 1 auto" } },
      h("div", { style: { fontSize: "13.5px", fontWeight: 700 } }, opts.title),
      details.map(function (text, i) {
        return detailLine(h, text, "d" + i);
      }),
      opts.hint
        ? h(
            "div",
            { style: { fontSize: "11.5px", opacity: 0.78, lineHeight: 1.45, marginTop: "3px", wordBreak: "break-word" } },
            opts.hint,
          )
        : null,
    ),
    opts.badge ? statusBadge(h, opts.ok, opts.badge) : null,
  );
}

// sourceText: "source: PATH" — how the CLI resolved (or tried to).
function sourceText(st) {
  return "source: " + (SOURCE_LABEL[st.source] || st.source || "unknown");
}

// codexbarRow: ✅ "working" with version, how it resolved, and the resolved path;
// otherwise ❌ with the raw failure AND the backend's hint for fixing it. The
// badge separates "never got a binary" (missing) from "got one that won't run"
// (not working), because those need different fixes.
function codexbarRow(h, st) {
  st = st || {};
  if (st.installed) {
    var bits = [];
    if (st.version) bits.push("v" + st.version);
    bits.push(sourceText(st));
    return statusRow(h, {
      ok: true,
      title: "codexbar CLI",
      detail: [bits.join(" · "), st.command],
      badge: "working",
    });
  }
  var error = st.error || "codexbar could not be resolved";
  return statusRow(h, {
    ok: false,
    title: "codexbar CLI",
    detail: [st.command ? sourceText(st) + " · " + st.command : sourceText(st), error],
    hint: st.hint || "Set a path to the codexbar CLI in the settings above.",
    badge: st.stage === "probe" ? "not working" : "missing",
  });
}

// refreshGlyph: a circular-arrows icon for the header re-check affordance.
function refreshGlyph(h) {
  return h(
    "svg",
    {
      width: 13,
      height: 13,
      viewBox: "0 0 24 24",
      fill: "none",
      stroke: "currentColor",
      strokeWidth: 2,
      strokeLinecap: "round",
      strokeLinejoin: "round",
      "aria-hidden": "true",
      style: { flex: "0 0 auto" },
    },
    h("path", { d: "M3 12a9 9 0 0 1 15-6.7L21 8" }),
    h("path", { d: "M21 3v5h-5" }),
    h("path", { d: "M21 12a9 9 0 0 1-15 6.7L3 16" }),
    h("path", { d: "M3 21v-5h5" }),
  );
}

function settingsStatusBody(host, state, reload, update, updateState) {
  updateState = updateState || {};
  var busy = !!(state.loading || updateState.loading);
  var h = host.jsx;
  var d = state.data;

  var when = state.loading ? "checking…" : d && d.generated_at ? "refreshed " + relTime(d.generated_at) : "";
  var header = h(
    "div",
    { style: { display: "flex", justifyContent: "space-between", alignItems: "center", gap: "10px", marginBottom: "12px" } },
    h("div", { style: { fontSize: "13px", fontWeight: 600 } }, "Usage connection"),
    h(
      "button",
      {
        type: "button",
        onClick: reload,
        disabled: busy,
        title: "Re-check integrations",
        style: {
          display: "inline-flex",
          alignItems: "center",
          gap: "5px",
          border: "none",
          background: "transparent",
          padding: 0,
          cursor: busy ? "default" : "pointer",
          color: "inherit",
          opacity: busy ? 0.45 : 0.7,
          fontSize: "11.5px",
        },
      },
      refreshGlyph(h),
      when ? h("span", null, when) : null,
    ),
  );

  var body;
  if (state.error) {
    body = h("div", { style: { fontSize: "12px", color: COLOR.high } }, "Couldn't load status: " + state.error);
  } else if (!d) {
    body = h("div", { style: { fontSize: "12px", opacity: 0.6 } }, "Checking integrations…");
  } else {
    body = h(
      "div",
      { style: { display: "flex", flexDirection: "column", gap: "14px" } },
      codexbarRow(h, d.codexbar),
      d.codexbar && d.codexbar.source === "download"
        ? h("div", null,
            h(host.ui.Button, { type: "button", onClick: update, disabled: busy },
              updateState.loading ? "Updating CodexBar…" : "Update CodexBar"),
            h("div", { style: { fontSize: "12px", opacity: 0.65, marginTop: "6px" } },
              "Download and use the latest stable CLI release."))
        : h("div", { style: { fontSize: "12px", opacity: 0.65 } },
            d.codexbar && d.codexbar.source === "path"
              ? "Update CodexBar with the package manager that installed it."
              : "Update your configured CLI externally, or clear the CLI command to use managed downloads."),
      updateState.error ? h("div", { role: "alert", style: { fontSize: "12px", color: COLOR.high } },
        "Couldn't update CodexBar: " + updateState.error) : null,
      updateState.message ? h("div", { role: "status", style: { fontSize: "12px" } }, updateState.message) : null,
    );
  }
  return h("div", null, header, body);
}

function makeCursorTeamSettings(host) {
  var React = host.React, h = host.jsx;
  return function CursorTeamSettings(props) {
    var stateHook = React.useState({ loading: true, saving: false, data: null, error: null, message: null });
    var state = stateHook[0], setState = stateHook[1];
    var choiceHook = React.useState("");
    var choice = choiceHook[0], setChoice = choiceHook[1];
    var mounted = React.useRef(false), generation = React.useRef(0), busy = React.useRef(false);

    function load() {
      if (!mounted.current || busy.current) return;
      busy.current = true;
      var request = ++generation.current;
      setState(function (s) { return Object.assign({}, s, { loading: true, error: null, message: null }); });
      host.api.fetch("webhooks/cursor-teams")
        .then(function (r) { return r.json().then(function (data) {
          if ((!r.ok || data.error) && (typeof data.selected_team_id !== "string" || data.selection_known === false)) throw new Error(data.error || "Couldn't load Cursor teams.");
          return data;
        }); })
        .then(function (data) {
          if (!mounted.current || generation.current !== request) return;
          busy.current = false;
          setChoice(data.selected_team_id || "");
          setState({ loading: false, saving: false, data: data, error: data.error || null, message: null });
        })
        .catch(function (err) {
          if (!mounted.current || generation.current !== request) return;
          busy.current = false;
          setState(function (s) { return Object.assign({}, s, { loading: false, error: err.message || String(err) }); });
        });
    }

    function save(accountOnly) {
      var target = accountOnly === true ? "" : choice;
      if (!mounted.current || busy.current || (accountOnly !== true && (!state.data || target === state.data.selected_team_id))) return;
      busy.current = true;
      var request = ++generation.current;
      setState(function (s) { return Object.assign({}, s, { saving: true, error: null, message: null }); });
      host.api.fetch("webhooks/cursor-team", {
        method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ team_id: target }),
      })
        .then(function (r) { return r.json().then(function (data) {
          if (!r.ok || data.error) throw new Error(data.error || "Couldn't save the Cursor team.");
          return data;
        }); })
        .then(function (data) {
          if (!mounted.current || generation.current !== request) return;
          busy.current = false;
          setChoice(data.selected_team_id);
          setState(function (s) { return Object.assign({}, s, {
            saving: false, data: Object.assign({}, s.data, { selected_team_id: data.selected_team_id }), message: "Team saved. Usage is refreshing.",
          }); });
          if (props.onSaved) props.onSaved();
        })
        .catch(function (err) {
          if (!mounted.current || generation.current !== request) return;
          busy.current = false;
          setState(function (s) { return Object.assign({}, s, { saving: false, error: err.message || String(err) }); });
        });
    }

    React.useEffect(function () {
      mounted.current = true;
      load();
      return function () { mounted.current = false; generation.current++; busy.current = false; };
    }, []);

    var teams = state.data && state.data.teams || [];
    var saved = state.data && state.data.selected_team_id || "";
    var missing = saved && !teams.some(function (team) { return team.id === saved; });
    var disabled = state.loading || state.saving || props.disabled;
    var names = Object.create(null);
    teams.forEach(function (team) { names[team.name] = (names[team.name] || 0) + 1; });
    return h("div", null,
      h("label", { htmlFor: "provider-usage-cursor-team", style: { fontSize: "13px", fontWeight: 600 } }, "Team"),
      h("p", { style: { fontSize: "12px", opacity: 0.65, margin: "6px 0 12px" } }, "Choose which team's usage to show. Account usage (automatic) keeps account-wide usage when optional details fail. A selected team shows only that team's usage for your member account. Choose and save to change scope."),
      h("div", { style: { display: "flex", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
        h("div", { className: "provider-settings-select", style: { flex: "1 1 200px", minWidth: 0, maxWidth: "100%" } },
          h("select", {
            id: "provider-usage-cursor-team", "aria-label": "Cursor team", value: choice, disabled: disabled || !state.data,
            className: "provider-settings-control",
            onChange: function (event) {
              setChoice(event.target.value);
              setState(function (s) { return Object.assign({}, s, { error: null, message: null }); });
            },
          },
            h("option", { value: "" }, state.loading && !state.data ? "Loading teams…" : "Account usage (automatic)"),
            missing ? h("option", { value: saved, disabled: true }, (state.data.error ? "Saved team (" : "Unavailable team (") + saved + ")") : null,
            teams.map(function (team) { return h("option", { key: team.id, value: team.id }, team.name + (names[team.name] > 1 ? " (" + team.id + ")" : "")); }),
          ),
        ),
        h(host.ui.Button, { type: "button", style: { minHeight: "44px" }, disabled: disabled || !state.data || choice === saved, onClick: function () { save(); } }, state.saving ? "Saving…" : "Save team"),
        h(host.ui.Button, { type: "button", style: { minHeight: "44px" }, variant: "outline", disabled: disabled, onClick: load }, "Reload teams"),
        state.error && !state.data ? h(host.ui.Button, { type: "button", style: { minHeight: "44px" }, disabled: disabled, onClick: function () { save(true); } }, "Save account usage (automatic)") : null,
      ),
      missing ? h("p", { style: { fontSize: "12px", color: COLOR.warn } }, state.data.error ? "The saved team could not be checked. Your selection is unchanged. Retry authentication or choose and save account usage." : "Your saved team is no longer in this account. Choose another team or account usage.") : null,
      state.data && !teams.length && !state.error ? h("p", { style: { fontSize: "12px", opacity: 0.65 } }, "No teams were found for this Cursor account.") : null,
      state.error ? h("p", { role: "alert", style: { fontSize: "12px", color: COLOR.high, overflowWrap: "anywhere" } }, state.error) : null,
      state.message ? h("p", { role: "status", style: { fontSize: "12px", marginBottom: 0 } }, state.message) : null,
    );
  };
}

var SETTINGS_SECRET_MASK = "********";
var SETTINGS_FIELDS = {
  cursor_cookie_header: { label: "Session cookie", secret: true, hint: "Optional. Uses Cursor Desktop or Agent CLI automatically. For a remote host, save a cursor.com cookie here, then reload teams." },
  cursor_agent_keychain: { label: "Agent CLI Keychain", default: "off", options: [["off", "Off"], ["on", "Use on macOS"]], hint: "macOS only. Allows read-only access to the login saved by agent login; Keychain may ask once. Linux and Windows use the CLI auth file automatically." },
  cursor_desktop_keychain: { label: "Desktop Safe Storage", default: "off", options: [["off", "Off"], ["on", "Use on macOS without prompts"]], hint: "macOS only. Read Cursor Safe Storage from the Cursor Key or legacy Cursor account to decrypt Desktop's session. Background reads never prompt. If access is denied or requires approval, use Session cookie or choose and save Account usage (automatic). Agent CLI Keychain controls a separate credential." },
  augment_api_token: { label: "API token", secret: true, hint: "Analytics token from app.augmentcode.com/settings/personal-api-tokens." },
  augment_email: { label: "Account email", type: "email", hint: "Your Augment organization email." },
  augment_monthly_budget: { label: "Monthly budget", type: "number", min: 0, hint: "Leave empty to use the budget reported by Augment." },
  augment_resource: { label: "Plan unit", default: "credits", options: [["credits", "Credits"], ["usd", "USD"]] },
  opencodego_login: { label: "Login source", default: "auto", options: [["auto", "Automatic"], ["v2_oauth", "OpenCode v2 OAuth"], ["auth_json", "OpenCode Go (auth.json)"]], hint: "With v2 OAuth, all authenticated Kandev users can view and switch saved accounts. Enable only on trusted hosts." },
  copilot_monthly_credits: { label: "Included AI credits", type: "number", min: 0, hint: "Optional monthly allowance from GitHub, for example 25000. Fills a missing CodexBar total for display only. Leave empty to show only credits used when no total is reported. Does not change your billing limit." },
  codexbar_poll_minutes: { label: "Refresh every (minutes)", type: "number", min: 1, default: 5 },
  display_tab_percentage: { label: "Provider tab labels", default: "auto", options: [["auto", "Automatic (percentages for 3+)"], ["off", "Provider name"], ["on", "Usage percentage"]] },
  mistral_vibe_enabled: { label: "Mistral: use Vibe login", default: "off", options: [["off", "Off"], ["on", "On"]], hint: "Reads your Vibe Code plan with the login from `vibe login`. CodexBar's own Mistral provider works without this." },
  display_balance: { label: "Account balances", default: "amount", options: [["amount", "Amount"], ["bar", "Usage bar"]], hint: "For providers billed from a prepaid balance, such as DeepSeek. Those without a usage bar always show the amount." },
  display_follow_session: { label: "Follow the active session", default: "on", options: [["on", "On"], ["off", "Off"]], hint: "Shows the provider of the agent session you have open, when it can be told from the agent." },
  display_top_bar_mode: { label: "Top bar usage", default: "highest", options: [["highest", "Highest limit", "The most used limit"], ["rings", "Rings", "One ring per limit, up to two"], ["percentages", "Percentages", "Up to three limits"], ["both", "Rings and percentages", "The widest option"]], hint: "The outer ring is the shorter limit, such as 5-hour, and the inner ring the longer one, such as weekly. Providers with one limit show one ring." },
  display_status_bar_mode: { label: "Status bar", default: "off", options: [["off", "Off"], ["percentage", "Percentage"], ["meter", "Meter"], ["both", "Meter and percentage"]] },
  display_pill_providers: { label: "Status bar providers", default: "" },
  display_threshold_warn: { label: "Warning at (%)", type: "number", min: 0, max: 100, default: 75 },
  display_threshold_high: { label: "High usage at (%)", type: "number", min: 0, max: 100, default: 90 },
  codexbar_extra_providers: { label: "Also check these providers", hint: "Names separated by commas, for example deepseek, openrouter. They are checked in addition to the usual providers. Set each one up in CodexBar first, for example with its API key." },
  codexbar_command: { label: "CLI path", hint: "Leave empty to find or download CodexBar automatically." },
  omp_usage_enabled: { label: "Show usage", default: "off" },
  omp_usage_command: { label: "omp CLI path", hint: "Leave empty to use the omp command on PATH." },
};
var PROVIDER_SETTING_FIELDS = {
  omp: ["omp_usage_command"],
  opencodego: ["opencodego_login"],
  copilot: ["copilot_monthly_credits"],
  cursor: ["cursor_cookie_header", "cursor_desktop_keychain", "cursor_agent_keychain"],
  augment: ["augment_api_token", "augment_email", "augment_monthly_budget", "augment_resource"],
  mistral: ["mistral_vibe_enabled"],
};

function settingsList(value) {
  return String(value || "").toLowerCase().split(",").map(function (id) { return id.trim() === "opencode" ? "opencodego" : id.trim(); }).filter(Boolean);
}

function settingsProviderEnabled(config, id) {
  // omp is off until someone turns it on, and CodexBar's list does not apply to it.
  if (id === "omp" && config.omp_usage_enabled !== "on") return false;
  return settingsList(config.disabled_providers).indexOf(id) < 0 &&
    (id === "augment" || id === "omp" || (id === "mistral" && config.mistral_vibe_enabled === "on") || settingsProviderPolled(config, id));
}

// The extra providers add to the list, but do not turn an empty one into a list.
function settingsProviderPolled(config, id) {
  var allowed = settingsList(config.codexbar_providers);
  if (!allowed.length) return true;
  allowed = allowed.concat(settingsList(config.codexbar_extra_providers));
  return allowed.indexOf("all") >= 0 || allowed.indexOf(id) >= 0;
}

function settingsValue(config, key) {
  if (key.indexOf("enabled:") === 0) return settingsProviderEnabled(config, key.slice(8));
  var field = SETTINGS_FIELDS[key] || {};
  var value = config[key] == null ? field.default : config[key];
  return value == null ? "" : String(value);
}

function changedSettings(config, draft) {
  var changed = {};
  Object.keys(draft).forEach(function (key) {
    if (draft[key] !== settingsValue(config, key)) changed[key] = draft[key];
  });
  return changed;
}

// Only edited fields are merged into a fresh masked config. PATCH replaces the
// host's config wholesale, so submitting our stale form or a single section
// directly would erase other provider settings and stored credentials.
function applySettingsChanges(config, changed) {
  var next = Object.assign({}, config);
  // Switches come last: turning one on depends on the saved provider lists.
  var keys = Object.keys(changed), isSwitch = function (key) { return key.indexOf("enabled:") === 0; };
  keys.filter(function (key) { return !isSwitch(key); }).concat(keys.filter(isSwitch)).forEach(function (key) {
    var value = changed[key];
    if (isSwitch(key)) {
      var id = key.slice(8), disabled = settingsList(next.disabled_providers).filter(function (other) { return other !== id; });
      if (!value && id !== "omp") disabled.push(id);
      if (disabled.length) next.disabled_providers = disabled.join(",");
      else delete next.disabled_providers;
      if (id === "omp") {
        next.omp_usage_enabled = value ? "on" : "off";
        return;
      }
      var ownSource = id === "augment" || (id === "mistral" && next.mistral_vibe_enabled === "on");
      if (value && !ownSource && !settingsProviderPolled(next, id)) {
        next.codexbar_providers = settingsList(next.codexbar_providers).concat(id).join(",");
      }
      return;
    }
    var field = SETTINGS_FIELDS[key];
    if (!field) throw new Error("Unknown setting.");
    if (value === "") { delete next[key]; return; }
    if (field.type === "number") {
      var number = Number(value);
      if (!String(value).trim() || !isFinite(number) || (field.min != null && number < field.min) || (field.max != null && number > field.max)) {
        throw new Error("Enter a valid value for " + field.label.toLowerCase() + ".");
      }
      next[key] = number;
    } else {
      next[key] = value;
    }
  });
  if (("display_threshold_warn" in changed || "display_threshold_high" in changed) &&
      Number(settingsValue(next, "display_threshold_warn")) >= Number(settingsValue(next, "display_threshold_high"))) {
    throw new Error("High usage must be above the warning threshold.");
  }
  return next;
}

function maskSettings(config) {
  var masked = Object.assign({}, config);
  Object.keys(SETTINGS_FIELDS).forEach(function (key) {
    if (SETTINGS_FIELDS[key].secret && masked[key]) masked[key] = SETTINGS_SECRET_MASK;
  });
  return masked;
}

function settingsProviders(data) {
  var found = Object.create(null);
  ((data && data.detected_providers) || []).forEach(function (provider) { found[provider.provider] = provider; });
  ((data && data.providers) || []).forEach(function (provider) {
    if (!found[provider.provider]) found[provider.provider] = { provider: provider.provider, via: "usage" };
  });
  return Object.keys(found).sort(function (a, b) { return providerLabel(a).localeCompare(providerLabel(b)); }).map(function (id) { return found[id]; });
}

// pickerField is a dropdown of checkboxes. options are [value, label, checked].
function pickerField(host, key, label, summary, options, toggle, disabled, hint) {
  var h = host.jsx, id = "provider-setting-" + key;
  return h("div", { key: key, style: { minWidth: 0 } },
    h("div", { id: id + "-label", style: { fontWeight: 600, fontSize: "13px", marginBottom: "6px" } }, label),
    h("details", { id: id },
      h("summary", { className: "provider-settings-control provider-settings-picker-summary", "aria-labelledby": id + "-label " + id + "-summary", "aria-disabled": disabled,
        onClick: function (event) { if (disabled) event.preventDefault(); },
      }, h("span", { id: id + "-summary", title: summary }, summary)),
      h("fieldset", { className: "provider-settings-picker-options", disabled: disabled, "aria-labelledby": id + "-label" },
        options.map(function (option) {
          return h("label", { key: option[0], style: { display: "flex", alignItems: "center", gap: "8px", minHeight: "44px", overflowWrap: "anywhere" } },
            h("input", { type: "checkbox", value: option[0], checked: option[2],
              onChange: function (event) { toggle(option[0], event.target.checked); },
            }), option[1]);
        }),
        h("p", { style: { margin: "4px 0 0", fontSize: "12px", color: "var(--muted-foreground)" } }, hint)),
    ),
  );
}

// shownProvidersField filters every provider from one place. It edits the same
// draft values as the Show usage switch in each provider's section.
function shownProvidersField(host, value, change, disabled, providers) {
  var options = providers.map(function (provider) {
    return [provider.provider, providerLabel(provider.provider), value("enabled:" + provider.provider)];
  });
  var shown = options.filter(function (option) { return option[2]; });
  var summary = shown.length === options.length ? "All providers"
    : shown.map(function (option) { return option[1]; }).join(", ") || "None";
  return pickerField(host, "shown_providers", "Providers shown", summary, options, function (id, checked) {
    change("enabled:" + id, checked);
  }, disabled, "Clear a provider to pause it and hide its usage everywhere.");
}

function statusProvidersField(host, key, value, change, disabled, providers) {
  var selected = settingsList(value).filter(function (item, i, list) { return list.indexOf(item) === i; });
  if (!selected.length) selected = ["current"];
  var options = [["current", "Selected provider"], ["all", "All providers"]];
  providers.map(function (provider) { return provider.provider; }).concat(selected).forEach(function (provider) {
    if (!options.some(function (option) { return option[0] === provider; })) options.push([provider, providerLabel(provider)]);
  });
  var all = selected.indexOf("all") >= 0;
  var summary = all ? "All providers" : selected.map(function (provider) {
    return provider === "current" ? "Selected provider" : providerLabel(provider);
  }).join(", ");
  return pickerField(host, key, "Status bar providers", summary, options.map(function (option) {
    return [option[0], option[1], all ? option[0] === "all" : selected.indexOf(option[0]) >= 0];
  }), function (id, checked) {
    var next = all ? [] : selected.filter(function (provider) { return provider !== id; });
    if (checked) next = id === "all" ? ["all"] : next.concat(id);
    change(key, next.join(","));
  }, disabled, "Choose several providers or All providers. With none specified, the status bar follows the selected provider.");
}

// Each choice shows what it does to the top-bar button, with sample usage.
function topBarModeField(host, key, value, change, disabled) {
  var h = host.jsx, spec = SETTINGS_FIELDS[key], id = "provider-setting-" + key;
  var limits = [{ label: "5-hour", utilization_pct: 80 }, { label: "weekly", utilization_pct: 28 }];
  return h("fieldset", { key: key, id: id, disabled: disabled, "aria-describedby": id + "-hint", style: { gridColumn: "1 / -1", minWidth: 0, margin: 0, padding: 0, border: "none" } },
    h("legend", { style: { fontWeight: 600, fontSize: "13px", marginBottom: "6px", padding: 0 } }, spec.label),
    h("div", { style: { display: "grid", gridTemplateColumns: "repeat(auto-fit,minmax(min(100%,300px),1fr))", gap: "8px" } }, spec.options.map(function (option) {
      var checked = option[0] === value, parts = topBarParts(option[0]);
      return h("label", { key: option[0], style: {
        display: "flex", alignItems: "center", gap: "10px", minWidth: 0, minHeight: "52px", padding: "8px 10px", cursor: disabled ? "default" : "pointer",
        border: "1px solid " + (checked ? COLOR.accent : "var(--border)"), borderRadius: "8px",
      } },
        h("input", { type: "radio", name: id, value: option[0], checked: checked, onChange: function () { change(key, option[0]); }, style: { flex: "0 0 auto", margin: 0, accentColor: COLOR.accent } }),
        h("span", { style: { flex: "1 1 auto", minWidth: 0, fontSize: "13px" } }, option[1],
          h("span", { style: { display: "block", fontSize: "12px", color: "var(--muted-foreground)" } }, option[2])),
        h("span", { "aria-hidden": "true", "data-top-bar-preview": option[0], style: {
          display: "inline-flex", alignItems: "center", gap: "6px", flex: "0 0 auto", height: "28px", padding: "0 8px",
          border: "1px solid var(--border)", borderRadius: "6px", fontSize: "12px", fontWeight: 500,
        } },
          providerIcon(h, "claude", 14),
          parts.rings ? limitRings(h, limits, 75, 90) : null,
          parts.percentages ? limitPercentages(h, limits, 75, 90) : null,
          option[0] === "highest" ? h("span", { className: WARN_TEXT_CLASS }, "80%") : null));
    })),
    h("p", { id: id + "-hint", style: { fontSize: "12px", opacity: 0.65, lineHeight: 1.5, margin: "6px 0 0" } }, spec.hint));
}

function configurationField(host, key, value, change, disabled, providers) {
  if (key === "display_top_bar_mode") return topBarModeField(host, key, value, change, disabled);
  if (key === "display_pill_providers") return statusProvidersField(host, key, value, change, disabled, providers);
  var h = host.jsx, spec = SETTINGS_FIELDS[key], id = "provider-setting-" + key;
  var props = {
    id: id, value: spec.secret && value === SETTINGS_SECRET_MASK ? "" : value, disabled: disabled,
    onChange: function (event) { change(key, event.target.value); },
    className: "provider-settings-control",
  };
  var options = spec.options ? spec.options.slice() : null;
  if (options && !options.some(function (option) { return option[0] === value; })) options.push([value, value.split(",").map(providerLabel).join(", ")]);
  var input = options
    ? h("div", { className: "provider-settings-select" },
      h("select", props, options.map(function (option) { return h("option", { key: option[0], value: option[0] }, option[1]); })))
    : h("input", Object.assign({}, props, { type: spec.secret ? "password" : spec.type || "text", min: spec.min, max: spec.max, step: "any", autoComplete: "off", placeholder: spec.secret && value === SETTINGS_SECRET_MASK ? "Saved securely" : undefined }));
  return h("div", { key: key, style: { minWidth: 0 } },
    h("label", { htmlFor: id, style: { display: "block", fontWeight: 600, fontSize: "13px", marginBottom: "6px" } }, spec.label),
    input,
    spec.secret && value === SETTINGS_SECRET_MASK ? h("button", { type: "button", disabled: disabled, onClick: function () { change(key, ""); }, style: { border: "none", background: "none", padding: "6px 0 0", color: "inherit", fontSize: "12px", cursor: "pointer" } }, "Clear saved " + spec.label.toLowerCase()) : null,
    spec.hint ? h("p", { style: { fontSize: "12px", opacity: 0.65, lineHeight: 1.5, margin: "6px 0 0", overflowWrap: "anywhere" } }, spec.hint) : null,
  );
}

function settingsPlan(plan) {
  return plan ? plan.charAt(0).toUpperCase() + plan.slice(1) : "";
}

function settingsFoundVia(via) {
  return { cli: "App installed on this machine", app: "Desktop app installed", configuration: "Local configuration found", usage: "Usage connection found", settings: "Added in Shared settings" }[via] || "Provider detected";
}

function settingsSource(source) {
  return { omp: "omp CLI", oauth: "OAuth", web: "Provider dashboard", cli: "Local CLI", analytics: "Augment Analytics", "cursor-team": "Cursor team dashboard" }[source] || source || "Provider connection";
}

function settingsUpdated(at) {
  var elapsed = Date.now() - new Date(at).getTime();
  if (!at || !isFinite(elapsed)) return "Not checked yet";
  if (elapsed < 60000) return "Updated just now";
  if (elapsed < 3600000) return "Updated " + Math.floor(elapsed / 60000) + "m ago";
  if (elapsed < 86400000) return "Updated " + Math.floor(elapsed / 3600000) + "h ago";
  return "Updated " + Math.floor(elapsed / 86400000) + "d ago";
}

function settingsConnection(provider, usage, failure, enabled, pending, config) {
  var id = provider.provider, name = providerLabel(id);
  if (!enabled) return { label: "Paused", tone: "neutral", summary: "Usage is paused", hint: "Enable Show usage to include this provider in your usage displays." };
  if (usage && failure) return { label: "Refresh failed", tone: "warning", summary: "Showing earlier usage", hint: "The latest refresh failed. Check the connection details below and refresh again." };
  if (usage) return { label: "Connected", tone: "good", summary: settingsPlan(usage.plan) || settingsSource(usage.source) };
  if (id === "augment" && (!config.augment_api_token || !config.augment_email)) {
    return { label: "Needs setup", tone: "warning", summary: "Connect Augment Analytics", hint: "Add your Analytics API token and account email below to read monthly usage. You can also choose your plan unit and budget." };
  }
  if (pending) return { label: "Checking usage", tone: "neutral", summary: settingsFoundVia(provider.via), hint: "Reading usage in the background. You can configure this provider while it loads." };
  if (failure) {
    if (id === "omp") {
      return { label: "Unavailable", tone: "warning", summary: "omp usage could not be read", hint: "Run omp usage on the machine running Kandev to see why, then refresh usage. The error is in Connection details below." };
    }
    if (id === "devin" && failure.code === "devin_authorization") {
      return { label: "Needs setup", tone: "warning", summary: "Configure Devin authentication in CodexBar", hint: failure.setup && failure.setup.hint || "Set up Devin authentication in the CodexBar installation used by Kandev, then refresh usage." };
    }
    if (id === "copilot" && failure.code === "copilot_authorization") {
      return { label: "Needs setup", tone: "warning", summary: "Authorize Copilot in CodexBar", hint: failure.setup && failure.setup.hint || "Copilot CLI sign-in and CodexBar authorization are separate. Update CodexBar, then refresh usage for setup instructions." };
    }
    if (id === "cursor" && failure.code === "cursor_team_lookup") {
      return { label: "Team unavailable", tone: "warning", summary: "Selected team lookup failed", hint: (failure.account_usage_available ? "CodexBar returned account usage, but authentication or lookup for the selected team failed. " : "The selected team's usage could not be verified. ") + "Check Connection details below for the affected credential source. For Desktop encryption on macOS, use Desktop Safe Storage. For Agent CLI sessions, run agent login on the Kandev host and enable Agent CLI Keychain on macOS if needed. Session cookie is an alternative. Then reload teams. To use account-wide usage, choose and save Account usage (automatic) below." };
    }
    var signIn = /unauthori[sz]ed|not signed|sign in|log.?in|expired|credential|\b401\b/i.test(failure.message || "");
    return {
      label: signIn ? "Sign-in needed" : "Unavailable", tone: "warning",
      summary: signIn ? "Check your " + name + " sign-in" : "Usage could not be read",
      hint: id === "augment" ? "Check the Analytics token and account email below, then refresh usage." :
        id === "mistral" && config && config.mistral_vibe_enabled === "on" ? "Sign in with `vibe login` on the machine running Kandev — this plugin reuses that login read-only. Then refresh usage." :
        id === "cursor" ? "Check Connection details below. For encrypted Desktop sessions on macOS, use Desktop Safe Storage or Session cookie. Agent CLI Keychain applies only to agent login. Then reload teams and refresh usage." :
        signIn ? "Check your " + name + " sign-in on the machine running Kandev, then refresh usage. CodexBar diagnostics and updates are in Shared settings → Advanced." :
        "Refresh usage to retry. Check Connection details for service, network, or source errors. CodexBar diagnostics and updates are in Shared settings → Advanced.",
    };
  }
  return { label: "Detected", tone: "neutral", summary: settingsFoundVia(provider.via), hint: "No usage has been reported yet. Check your " + name + " connection on this machine, then refresh usage." };
}

function settingsProviderSummary(host, provider, usage, connection, enabled, warn, high, translation) {
  var h = host.jsx, detail = enabled && usage ? statusMeterDetail(usage, false, translation) : null;
  return h("summary", { className: "provider-settings-summary" },
    h("span", { className: "provider-settings-chevron", "aria-hidden": true }, "›"),
    h("span", { className: "provider-settings-icon" }, providerIcon(h, provider.provider, 23)),
    h("span", { className: "provider-settings-heading" },
      h("span", { className: "provider-settings-title" }, providerLabel(provider.provider),
        h("span", { className: "provider-settings-badge", "data-tone": connection.tone }, connection.label)),
      h("span", { className: "provider-settings-subtitle" }, connection.summary,
        usage && enabled && usage.team_name ? " · " + usage.team_name : null)),
    detail && detail.balance ? h("span", { className: "provider-settings-preview", "data-settings-summary-preview": true },
      h("span", null, h("strong", { style: { color: detail.problem ? COLOR.problem : undefined } }, detail.used), detail.problem ? null : " · " + detail.label)) :
    detail && detail.window ? h("span", { className: "provider-settings-preview", "data-settings-summary-preview": true },
      h("span", null, h("strong", null, detail.used), " · " + detail.label),
      h("span", { className: "provider-settings-preview-track", "aria-hidden": true }, h("span", { style: { width: detail.pct + "%", background: tierColor(detail.reached ? 100 : detail.pct, warn, high) } }))) :
      usage && enabled && usage.detail ? h("span", { className: "provider-settings-preview" }, usage.detail) : null,
  );
}

function settingsProviderDetails(host, provider, usage, failure, connection, pending, report, translation) {
  var h = host.jsx;
  return h("div", { className: "provider-settings-details" },
    usage ? h("div", { className: "provider-settings-usage" },
      usage.detail ? h("p", { className: "provider-settings-consumption" }, usage.detail) : null,
      (usage.windows || []).length || usage.antigravity_quota_groups ? h("div", { className: "provider-settings-quotas", "aria-label": providerLabel(provider.provider) + " usage" },
        providerWindows(h, usage, report && report.warn_threshold, report && report.high_threshold, translation)) : null,
      usage.balance ? h("div", { className: "provider-settings-quotas" }, h("div", null, balancePanel(h, usage, translation))) : null,
      cursorExtrasPanel(h, usage, translation),
      copilotCreditsPanel(h, usage, report && report.warn_threshold, report && report.high_threshold),
      resetCreditsPanel(h, usage),
      usage.detail_warning && usage.provider !== "cursor" ? h("p", { className: "provider-settings-notice" }, usage.detail_warning) : null,
    ) : h("div", { className: "provider-settings-notice", "data-tone": connection.tone },
      h("strong", null, connection.summary), h("p", null, connection.hint)),
    !usage && failure && failure.setup && failure.setup.command ? h("div", { className: "provider-settings-notice" },
      h("p", null, "Run on the Kandev host as the same operating-system user (" + failure.setup.shell + "):"),
      h("code", { tabIndex: 0, "aria-label": "Copilot authorization command", style: { display: "block", whiteSpace: "pre-wrap", overflowWrap: "anywhere", userSelect: "all", marginTop: "8px" } }, failure.setup.command)) : null,
    h("div", { className: "provider-settings-metadata" },
      h("span", null, settingsFoundVia(provider.via)),
      usage ? h("span", null, "Source: ", settingsSource(usage.source)) : null,
      h("span", { title: usage && usage.fetched_at || undefined }, pending ? "Refreshing usage…" : usage ? settingsUpdated(usage.fetched_at) :
        failure ? settingsUpdated(report && report.generated_at).replace("Updated", "Checked") : "Not checked yet")),
    failure ? h("details", { className: "provider-settings-diagnostics" },
      h("summary", null, "Connection details"), h("p", null, failure.message)) : null,
  );
}

var PROVIDER_SETTINGS_CSS = `
  #provider-usage-settings :is(.provider-settings-control, .provider-settings-picker-options) {
    box-sizing: border-box;
    min-width: 0;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--background);
  }
  #provider-usage-settings .provider-settings-control {
    display: block;
    width: 100%;
    min-height: 44px;
    padding: 8px 10px;
    color: inherit;
    font: inherit;
    font-size: 13px;
    line-height: 1.5;
  }
  #provider-usage-settings select.provider-settings-control {
    appearance: none;
  }
  #provider-usage-settings :is(select, summary).provider-settings-control {
    padding-inline-end: 32px;
  }
  #provider-usage-settings :is(.provider-settings-select, .provider-settings-picker-summary) {
    position: relative;
  }
  #provider-usage-settings :is(.provider-settings-select, .provider-settings-picker-summary)::after {
    content: "";
    box-sizing: border-box;
    position: absolute;
    top: 50%;
    inset-inline-end: 14px;
    width: 8px;
    height: 8px;
    border: solid var(--muted-foreground);
    border-width: 0 1.5px 1.5px 0;
    transform: translateY(-75%) rotate(45deg);
    pointer-events: none;
  }
  #provider-usage-settings .provider-settings-picker-summary {
    display: flex;
    align-items: center;
    list-style: none;
    cursor: pointer;
  }
  #provider-usage-settings .provider-settings-picker-summary[aria-disabled="true"] {
    cursor: default;
  }
  #provider-usage-settings .provider-settings-picker-summary > span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  #provider-usage-settings details[open] > .provider-settings-picker-summary {
    border-radius: 6px 6px 0 0;
  }
  #provider-usage-settings details[open] > .provider-settings-picker-summary::after {
    transform: translateY(-25%) rotate(225deg);
  }
  #provider-usage-settings .provider-settings-picker-options {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin: 0;
    padding: 0 10px 10px;
    border-top: 0;
    border-radius: 0 0 6px 6px;
    font-size: 13px;
  }
  @media (any-pointer: coarse) {
    #provider-usage-settings .provider-settings-control {
      font-size: 16px;
    }
  }
` +
  '#provider-usage-settings .provider-settings-summary{display:flex;align-items:center;gap:12px;cursor:pointer;list-style:none;padding:16px 18px;min-height:72px}' +
  '#provider-usage-settings .provider-settings-chevron{flex:none;color:var(--muted-foreground)}' +
  '#provider-usage-settings .provider-settings-icon{display:flex;align-items:center;justify-content:center;flex:none;width:38px;height:38px;border-radius:10px;background:var(--muted)}' +
  '#provider-usage-settings .provider-settings-heading{display:flex;flex:1;min-width:0;flex-direction:column;gap:5px}' +
  '#provider-usage-settings .provider-settings-title{display:flex;align-items:center;gap:10px;flex-wrap:wrap;font-size:14px;font-weight:650}' +
  '#provider-usage-settings .provider-settings-subtitle{font-size:12px;color:var(--muted-foreground);overflow-wrap:anywhere;line-height:1.5}' +
  '#provider-usage-settings .provider-settings-badge{border-radius:20px;padding:2px 7px;font-size:10px;font-weight:550;background:var(--muted);color:var(--muted-foreground)}' +
  '#provider-usage-settings .provider-settings-badge[data-tone="good"]{color:#279b71;background:color-mix(in srgb,#279b71 12%,transparent)}' +
  '#provider-usage-settings .provider-settings-badge[data-tone="warning"]{color:#b98236;background:color-mix(in srgb,#b98236 12%,transparent)}' +
  '#provider-usage-settings .provider-settings-preview{display:flex;flex-direction:column;gap:8px;width:170px;max-width:100%;overflow-wrap:anywhere;font-size:12px;font-variant-numeric:tabular-nums;color:var(--muted-foreground)}' +
  '#provider-usage-settings .provider-settings-preview strong{color:var(--foreground);font-weight:600}' +
  '#provider-usage-settings .provider-settings-preview-track{display:block;height:4px;overflow:hidden;border-radius:4px;background:var(--muted)}' +
  '#provider-usage-settings .provider-settings-preview-track>span{display:block;height:100%;border-radius:4px}' +
  '#provider-usage-settings .provider-settings-body{display:flex;flex-direction:column;gap:18px;padding:16px 18px 18px;border-top:1px solid var(--border)}' +
  '#provider-usage-settings .provider-settings-details,#provider-usage-settings .provider-settings-usage{display:flex;flex-direction:column;gap:14px;min-width:0}' +
  '#provider-usage-settings .provider-settings-quotas{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(210px,100%),1fr));gap:12px}' +
  '#provider-usage-settings .provider-settings-quotas>div{padding:14px;border:1px solid var(--border);border-radius:8px;background:color-mix(in srgb,var(--muted) 40%,transparent);min-width:0}' +
  '#provider-usage-settings .provider-settings-consumption{font-size:14px;font-weight:600;margin:0}' +
  '#provider-usage-settings .provider-settings-notice{padding:12px 14px;background:var(--muted);border-radius:8px;font-size:12px;line-height:1.6;margin:0;overflow-wrap:anywhere}' +
  '#provider-usage-settings .provider-settings-notice p{color:var(--muted-foreground);margin:4px 0 0}' +
  '#provider-usage-settings .provider-settings-metadata{display:flex;flex-wrap:wrap;gap:6px 18px;color:var(--muted-foreground);font-size:11px;line-height:1.5}' +
  '#provider-usage-settings .provider-settings-diagnostics{font-size:12px;overflow-wrap:anywhere;color:var(--muted-foreground)}' +
  '#provider-usage-settings .provider-settings-diagnostics summary{cursor:pointer;min-height:28px}' +
  '#provider-usage-settings .provider-settings-diagnostics p{margin:6px 0 0}' +
  '#provider-usage-settings .provider-settings-toolbar{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap}' +
  '#provider-usage-settings .provider-settings-toolbar[data-empty=true]{flex-direction:column;align-items:flex-start}' +
  '#provider-usage-settings .provider-settings-actions{display:flex;align-items:center;gap:8px;flex-wrap:wrap;max-width:100%}' +
  // A wide sidebar can narrow the card on a desktop viewport.
  '#provider-usage-settings [data-provider-settings]{container-type:inline-size}' +
  '@container(max-width:420px){#provider-usage-settings .provider-settings-summary{flex-wrap:wrap}#provider-usage-settings .provider-settings-preview{width:100%;margin-left:64px}}' +
  '@media(max-width:767px){#provider-usage-settings .provider-settings-toolbar{flex-direction:column;align-items:flex-start}}' +
  '@media(max-width:639px){#provider-usage-settings .provider-settings-summary{flex-wrap:wrap;gap:10px;padding:14px}#provider-usage-settings .provider-settings-preview{width:100%;margin-left:64px}#provider-usage-settings .provider-settings-body{padding:14px}#provider-usage-settings .provider-settings-title{gap:6px}}';

function makeSettingsStatus(host) {
  var React = host.React;
  var h = host.jsx;
  var ui = host.ui;
  var CursorTeamSettings = makeCursorTeamSettings(host);

  return function SettingsStatus(props) {
    var ctx = (props && props.slotProps) || {};
    var translation = usePluginTranslation(host);
    // The host scopes this slot to the plugin whose page is open; guard defensively
    // so we never render on another plugin's settings page.
    if (ctx.pluginId && ctx.pluginId !== "kandev-provider-usage") return null;

    var stateHook = React.useState({ loading: true, data: null, error: null });
    var state = stateHook[0];
    var setState = stateHook[1];
    useUsageExpiry(React, state.data);
    var updateHook = React.useState({ loading: false, error: null, message: null });
    var updateState = updateHook[0], setUpdateState = updateHook[1];
    var updating = React.useRef(false);
    var mounted = React.useRef(true);
    var usageGeneration = React.useRef(0);
    var updateGeneration = React.useRef(0);
    var pendingAccountRefresh = React.useRef(null);
    var providerRequest = React.useRef(null);
    var discoveryHook = React.useState({ loading: true, data: null, error: null });
    var discovery = discoveryHook[0], setDiscovery = discoveryHook[1];
    var discoveryGeneration = React.useRef(0);
    var configHook = React.useState({ loading: true, data: null, error: null });
    var configState = configHook[0], setConfigState = configHook[1];
    var draftHook = React.useState({}), draft = draftHook[0], setDraft = draftHook[1];
    var saveHook = React.useState({ loading: false, error: null, message: null });
    var saveState = saveHook[0], setSaveState = saveHook[1];
    var saving = React.useRef(false), configGeneration = React.useRef(0);

    function readConfig() {
      return host.api.fetch("config", { cache: "no-store" }).then(function (r) { return r.json().then(function (data) {
        if (!r.ok || data.error) throw new Error(data.error || "Couldn't load settings.");
        return data.config || {};
      }); });
    }

    function loadConfig() {
      var generation = ++configGeneration.current;
      setConfigState(function (s) { return Object.assign({}, s, { loading: true, error: null }); });
      readConfig().then(function (config) {
        if (!mounted.current || generation !== configGeneration.current) return;
        setConfigState({ loading: false, data: config, error: null });
      }).catch(function (err) {
        if (!mounted.current || generation !== configGeneration.current) return;
        setConfigState(function (s) { return Object.assign({}, s, { loading: false, error: err.message || String(err) }); });
      });
    }

    function loadDiscovery() {
      if (!mounted.current || updating.current) return;
      var generation = ++discoveryGeneration.current;
      setDiscovery(function (s) { return { loading: true, data: s.data, error: null }; });
      host.api.fetch("webhooks/discovery", { cache: "no-store" }).then(function (r) { return r.json().then(function (data) {
        if (!r.ok || data.error) throw new Error(data.error || "Couldn't scan local providers.");
        return data;
      }); }).then(function (data) {
        if (!mounted.current || generation !== discoveryGeneration.current) return;
        setDiscovery({ loading: false, data: data, error: null });
      }).catch(function (err) {
        if (!mounted.current || generation !== discoveryGeneration.current) return;
        setDiscovery(function (s) { return { loading: false, data: s.data, error: err.message || String(err) }; });
      });
    }

    function change(key, value) {
      setDraft(function (s) { var next = Object.assign({}, s); next[key] = value; return next; });
      setSaveState({ loading: false, error: null, message: null });
    }

    function saveConfig() {
      if (saving.current || updating.current || !configState.data) return;
      var changed = changedSettings(configState.data, draft);
      if (!Object.keys(changed).length) return;
      try { applySettingsChanges(configState.data, changed); }
      catch (err) { setSaveState({ loading: false, error: err.message, message: null }); return; }
      saving.current = true;
      // Config saves restart the plugin. Release this page's usage request
      // first so the host does not wait for a slow provider before restarting.
      usageGeneration.current++;
      if (providerRequest.current && providerRequest.current.abort) providerRequest.current.abort();
      providerRequest.current = null;
      setState(function (s) { return Object.assign({}, s, { loading: false }); });
      var generation = ++configGeneration.current;
      setSaveState({ loading: true, error: null, message: null });
      var submitted;
      readConfig().then(function (latest) {
        if (!mounted.current || generation !== configGeneration.current) return;
        submitted = applySettingsChanges(latest, changed);
        // The host's scoped fetch always appends a slash. Config PATCH targets
        // the plugin record itself, so use its exact URL on the same backend.
        return fetch((host.api.baseUrl || "") + "/api/plugins/kandev-provider-usage", {
          method: "PATCH", credentials: "include", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ config: submitted }),
        });
      }).then(function (r) {
        if (!r) return;
        return r.json().then(function (data) {
          if (!r.ok || data.error) throw new Error(data.error || "Couldn't save settings.");
          if (!mounted.current || generation !== configGeneration.current) return;
          saving.current = false;
          setConfigState({ loading: false, data: maskSettings(submitted), error: null });
          setDraft({});
          setSaveState({ loading: false, error: null, message: "Settings saved." });
          loadDiscovery();
          fetchProviders({ restart: true });
        });
      }).catch(function (err) {
        if (!mounted.current || generation !== configGeneration.current) return;
        saving.current = false;
        setSaveState({ loading: false, error: err.message || String(err), message: null });
        if (pendingAccountRefresh.current) fetchProviders();
      });
    }

    // Keep the current cards while usage loads. A pending read is shared by
    // timer ticks; saves and team changes replace it and discard its response.
    function fetchProviders(opts) {
      opts = opts || {};
      if (!mounted.current || updating.current || saving.current) return;
      if (switchingOpenCode) return;
      // A shared switch can finish while a save or CLI update blocks reads.
      // Let the first read after that operation reconcile the account.
      if (pendingAccountRefresh.current) {
        opts = pendingAccountRefresh.current;
        pendingAccountRefresh.current = null;
      }
      if (providerRequest.current && !opts.restart) return;
      if (providerRequest.current && providerRequest.current.abort) providerRequest.current.abort();
      var controller = typeof AbortController === "function" ? new AbortController() : null;
      providerRequest.current = controller || {};
      var generation = ++usageGeneration.current;
      setState(function (s) { return { loading: true, data: s.data, error: null }; });
      host.api
        .fetch("webhooks/providers" + (opts.backendRefresh ? "?refresh=1" : ""), controller ? { signal: controller.signal } : undefined)
        .then(function (r) { return r.json().then(function (data) {
          if (!r.ok || data.error) throw new Error(data.error || "Couldn't load usage.");
          return data;
        }); })
        .then(function (data) {
          if (!mounted.current || generation !== usageGeneration.current) return;
          providerRequest.current = null;
          if (opts.switchError && data.opencode_accounts) data.opencode_accounts.switchError = opts.switchError;
          setState({ loading: false, data: data, error: null });
        })
        .catch(function (err) {
          if (!mounted.current || generation !== usageGeneration.current) return;
          providerRequest.current = null;
          setState(function (s) { return { loading: false, data: s.data, error: String(err && err.message ? err.message : err) }; });
        });
    }

    function updateCodexbar() {
      if (!mounted.current || updating.current || saving.current) return;
      updating.current = true;
      usageGeneration.current++;
      if (providerRequest.current && providerRequest.current.abort) providerRequest.current.abort();
      providerRequest.current = null;
      var generation = ++updateGeneration.current;
      setUpdateState({ loading: true, error: null, message: null });
      host.api.fetch("webhooks/update", { method: "POST" })
        .then(function (r) {
          return r.json().then(function (data) {
            if (!r.ok || data.error) throw new Error(data.error || "Update request failed");
            return data;
          });
        })
        .then(function (data) {
          if (!mounted.current || generation !== updateGeneration.current) return;
          updating.current = false;
          setState(function (s) {
            return { loading: false, error: null, data: Object.assign({}, s.data, { codexbar: data.codexbar }) };
          });
          setUpdateState({ loading: false, error: null, message: data.message });
          fetchProviders({ silent: true });
        })
        .catch(function (err) {
          if (!mounted.current || generation !== updateGeneration.current) return;
          updating.current = false;
          setState(function (s) { return Object.assign({}, s, { loading: false }); });
          setUpdateState({ loading: false, error: String(err && err.message ? err.message : err), message: null });
          if (pendingAccountRefresh.current) fetchProviders();
        });
    }

    function load(force) { fetchProviders({ backendRefresh: force }); }

    React.useEffect(function () {
      mounted.current = true;
      load(false);
      loadConfig();
      loadDiscovery();
      return function () {
        mounted.current = false;
        usageGeneration.current++;
        updateGeneration.current++;
        configGeneration.current++;
        discoveryGeneration.current++;
        if (providerRequest.current && providerRequest.current.abort) providerRequest.current.abort();
        providerRequest.current = null;
      };
    }, []);

    useOpenCodeUpdates(React, setState, function () { usageGeneration.current++; }, function (error) {
      pendingAccountRefresh.current = { restart: true, backendRefresh: !!error, switchError: error };
      fetchProviders();
    });

    // Reflect the backend poller's updates (Augment consumption included) while
    // the card stays open, by silently re-reading the warm snapshot.
    React.useEffect(function () {
      var id = setInterval(function () { fetchProviders({ silent: true }); }, AUTO_REFRESH_MS);
      return function () { clearInterval(id); };
    }, []);

    var config = configState.data || {};
    var providerData = Object.assign({}, state.data || {}, discovery.data ? { detected_providers: discovery.data.detected_providers } : {});
    var providers = settingsProviders(providerData);
    var hasProviders = providers.length > 0;
    var ready = !!(configState.data && (discovery.data || state.data));
    var busy = saveState.loading || updateState.loading, changes = changedSettings(config, draft);
    var rescanPrimary = !hasProviders || !!discovery.error;
    var rescan = h(ui.Button, { key: "rescan", type: "button", variant: rescanPrimary ? "default" : "outline", onClick: loadDiscovery, disabled: discovery.loading || busy },
      discovery.loading ? "Scanning…" : translatedText(translation, "rescanProviders", "Rescan providers"));
    var refresh = hasProviders ? h(ui.Button, { key: "refresh", type: "button", variant: rescanPrimary ? "outline" : "default", onClick: function () { load(true); }, disabled: state.loading || busy },
      state.loading ? "Checking usage…" : "Refresh usage") : null;
    var providerStatus = "Usage and connections on the machine running Kandev.";
    if (discovery.loading) providerStatus = "Scanning for providers on this machine…";
    else if (!hasProviders) providerStatus = "No providers detected. Install or sign in to a provider on the machine running Kandev, then rescan.";
    else if (ready && state.loading) providerStatus = "Checking usage in the background. Settings are ready to edit.";
    var statusRole = !hasProviders || discovery.loading ? "status" : undefined;
    function value(key) { return key in draft ? draft[key] : settingsValue(config, key); }
    function field(key) { return configurationField(host, key, value(key), change, busy, providers); }
    var cardStyle = { padding: "16px 18px", minWidth: 0 };
    var gridStyle = { display: "grid", gridTemplateColumns: "repeat(auto-fit,minmax(min(230px,100%),1fr))", gap: "16px" };
    return h("div", { id: "provider-usage-settings", "data-ready": ready, style: { display: "flex", flexDirection: "column", gap: "12px" } },
      // The current host renders its schema fallback beside this slot. Retain
      // that schema for validation and secret masking, and replace the fallback
      // only while this complete editor is mounted and has loaded config.
      h("style", null, '[data-testid="plugin-detail-kandev-provider-usage"]:has(#provider-usage-settings[data-ready="true"]) [data-testid="plugin-settings-card"]{display:none}' +
        PROVIDER_SETTINGS_CSS +
        '#provider-usage-settings details[open]>summary .provider-settings-chevron{transform:rotate(90deg)}' +
        '#provider-usage-settings summary::-webkit-details-marker{display:none}' +
        '#provider-usage-settings :is(input,select,button,summary):focus-visible{outline:2px solid var(--ring,#8085e6);outline-offset:3px}'),
      h("div", { className: "provider-settings-toolbar", "data-empty": !hasProviders },
        h("div", null,
          h("h3", { style: { fontSize: "16px", fontWeight: 600, margin: 0 } }, "Detected providers"),
          h("p", { role: discovery.error ? "alert" : statusRole, style: { fontSize: "12px", color: discovery.error ? COLOR.high : "var(--muted-foreground)", margin: "5px 0 0", overflowWrap: "anywhere" } },
            discovery.error || providerStatus)),
        h("div", { className: "provider-settings-actions" }, rescanPrimary ? [rescan, refresh] : [refresh, rescan])),
      configState.error ? h("div", { role: "alert" }, configState.error, " ", h(ui.Button, { type: "button", onClick: loadConfig }, "Retry settings")) : null,
      state.error ? h("p", { role: "alert", style: { fontSize: "12px", color: COLOR.high } }, state.error) : null,
      !ready ? h("p", { style: { fontSize: "13px", opacity: 0.65 } }, !configState.error && (configState.loading || discovery.loading) ? translatedText(translation, "loadingSettings", "Loading settings…") : "Use the settings form below until configuration is available.") : h("div", { style: { display: "flex", flexDirection: "column", gap: "12px" } },
        providers.map(function (provider) {
          var id = provider.provider, enabled = value("enabled:" + id);
          var usage = ((state.data && state.data.providers) || []).find(function (p) { return p.provider === id; });
          var failure = ((state.data && state.data.unavailable) || []).find(function (p) { return p.provider === id; });
          var connection = settingsConnection(provider, usage, failure, enabled, state.loading, config);
          return h(ui.Card, { key: id, style: { padding: 0, minWidth: 0, gap: 0 } }, h("details", { "data-provider-settings": id },
            settingsProviderSummary(host, provider, usage, connection, enabled, providerData.warn_threshold, providerData.high_threshold, translation),
            h("div", { className: "provider-settings-body" },
              h("label", { style: { display: "flex", alignItems: "center", gap: "8px", fontSize: "13px" } },
                h("input", { type: "checkbox", checked: enabled, disabled: busy, onChange: function (event) { change("enabled:" + id, event.target.checked); } }), "Show usage"),
              settingsProviderDetails(host, provider, enabled ? usage : null, enabled ? failure : null, connection, enabled && state.loading, providerData, translation),
              id === "cursor" ? h(CursorTeamSettings, { disabled: busy, onSaved: function () { fetchProviders({ restart: true }); } }) : null,
              (PROVIDER_SETTING_FIELDS[id] || []).length ? h("div", { style: gridStyle },
                PROVIDER_SETTING_FIELDS[id].map(field),
                id === "opencodego" ? openCodePicker(host, providerData.opencode_accounts, busy || state.loading) : null) : null,
            ),
          ));
        }),
        h(ui.Card, { style: cardStyle },
          h("h3", { style: { fontSize: "14px", fontWeight: 600, margin: "0 0 16px" } }, "Shared settings"),
          h("div", { style: gridStyle }, field("display_top_bar_mode"), hasProviders ? shownProvidersField(host, value, change, busy, providers) : null,
            field("codexbar_poll_minutes"),
            providers.some(function (provider) { return provider.provider === "mistral"; }) ? null : field("mistral_vibe_enabled"),
            field("display_tab_percentage"), field("display_balance"), field("display_follow_session"), field("display_status_bar_mode"), value("display_status_bar_mode") !== "off" ? field("display_pill_providers") : null),
          h("details", { style: { marginTop: "18px" } },
            h("summary", { style: { display: "flex", gap: "8px", fontSize: "13px", cursor: "pointer", listStyle: "none" } }, h("span", { className: "provider-settings-chevron", "aria-hidden": true }, "›"), "Advanced"),
            h("div", { style: Object.assign({}, gridStyle, { marginTop: "16px" }) }, field("display_threshold_warn"), field("display_threshold_high"), field("codexbar_extra_providers"), field("codexbar_command"),
              // Its own section needs omp to be detected, which can take this path.
              providers.some(function (provider) { return provider.provider === "omp"; }) ? null : field("omp_usage_command")),
            h("div", { style: { marginTop: "20px" } }, settingsStatusBody(host, Object.assign({}, state, { loading: saveState.loading || updateState.loading }), function () { load(true); }, updateCodexbar, updateState))),
        ),
        h("div", { style: { display: "flex", flexWrap: "wrap", alignItems: "center", gap: "10px" } },
          h(ui.Button, { type: "button", disabled: busy || !Object.keys(changes).length, onClick: saveConfig }, saveState.loading ? "Saving settings…" : "Save settings"),
          Object.keys(changes).length ? h(ui.Button, { type: "button", variant: "outline", disabled: busy, onClick: function () { setDraft({}); setSaveState({ loading: false, error: null, message: null }); } }, "Discard changes") : null,
          saveState.message ? h("span", { role: "status", style: { fontSize: "12px" } }, saveState.message) : null,
          saveState.error ? h("span", { role: "alert", style: { fontSize: "12px", color: COLOR.high } }, saveState.error) : null),
      ),
    );
  };
}

// ==========================================================================
window.registerKandevPlugin("kandev-provider-usage", {
  initialize: function (registry, host) {
    if (registry && typeof registry.registerTranslations === "function") {
      registry.registerTranslations(TRANSLATIONS);
    }
    injectTopbarStyles();
    registry.registerComponent("main-top-bar", makeTopBarStatus(host));
    registry.registerComponent("chat-top-bar", makeTopBarStatus(host));
    registry.registerComponent("app-status-bar-right", makeAppStatusBarUsage(host));
    registry.registerComponent("plugin-settings", makeSettingsStatus(host));
  },
  destroy: function () {
    removeTopbarStyles();
  },
});
