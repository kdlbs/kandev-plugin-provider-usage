package main

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	configKeyBalance = "display_balance"
	balanceModeBar   = "bar"

	balanceAvailable = "available"
	balanceEmpty     = "empty"
	balanceUnusable  = "unusable"
)

// providerBalance is an account balance in the wording CodexBar reports. The
// amount keeps CodexBar's own formatting where it has one, and its currency is
// never inferred.
type providerBalance struct {
	Amount string       `json:"amount,omitempty"` // absent when CodexBar withholds it
	Status string       `json:"status"`
	Note   string       `json:"note,omitempty"`
	Rows   []balanceRow `json:"rows,omitempty"`

	// repeatsPlan is set when CodexBar's plan text repeats the amount, so the
	// display shows the amount in place of the plan.
	repeatsPlan bool
}

type balanceRow struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

const (
	unitMoney   = "money"
	unitCredits = "credits"
	unitPoints  = "points"
	unitHC      = "HC" // Charm Hypercredits
)

// Formats below were read from the CodexBar provider sources at v0.83.0 and
// v0.88.3 (Lumo, Tripo, Meshy, Higgsfield, SiliconFlow and Morse are v0.88.3 only).

// identityBalances report "Balance: <amount>" as their login method.
var identityBalances = map[string]string{"moonshot": unitMoney, "poe": unitPoints}

// detailBalances report the amount in a labelled row of usage.details. A provider
// belongs here when CodexBar marks it as balance-only, or when hasUnreadQuota can
// tell a prepaid reading from a quota that is merely unknown, unlike Grok's wallet.
var detailBalances = map[string]struct{ label, unit string }{
	"abliteration": {"Balance", unitMoney},
	"atlascloud":   {"Available balance", unitMoney},
	"fal":          {"Credit balance", unitMoney},
	"flora":        {"Available", unitMoney},
	"higgsfield":   {"Balance", unitCredits},
	"hyper":        {"Balance", unitHC},
	"linkup":       {"Credit balance", unitMoney},
	"lithosai":     {"Balance", unitMoney},
	"lumo":         {"Balance", unitCredits},
	"meshy":        {"Balance", unitCredits},
	"mimo":         {"Balance", unitMoney},
	"morse":        {"Balance", unitMoney},
	"openrouter":   {"Remaining", unitMoney},
	"parallel":     {"Balance", unitMoney},
	"replicate":    {"Credit balance", unitMoney},
	"sailresearch": {"Credit balance", unitMoney},
	"siliconflow":  {"Balance", unitMoney},
	"sofya":        {"Available credits", unitCredits},
	"tinyapi":      {"Available credits", unitCredits},
	"tripo":        {"Balance", unitCredits},
	"vercel":       {"Available balance", unitMoney},
	"xai":          {"Prepaid balance", unitMoney},
	"xapi":         {"Balance", unitMoney},
	"zai":          {"Account balance", unitMoney},
}

// costBalances report the amount as a number in usage.providerCost, under this
// period. Soniox's `used` is spend; the others repeat the balance there.
var costBalances = map[string]string{
	"claudeplatform": "Prepaid credits",
	"neuralwatt":     "Neuralwatt prepaid balance",
	"opencodego":     "Zen balance",
	"soniox":         "This month",
}

// invoicedBalances can keep working at zero, because the account may also be
// billed by invoice or plan. Their amount is shown but never read as exhaustion.
var invoicedBalances = map[string]bool{"claudeplatform": true, "replicate": true, "xai": true, "zai": true}

// exhaustedErrors are the provider errors that state an empty balance.
var exhaustedErrors = map[string]string{
	"aiand":        "ai& reports the organization is out of credits. Top up at console.aiand.com.",
	"sailresearch": "Sail Research disabled this API key because credits are exhausted.",
}

var (
	moneyPattern = regexp.MustCompile(`^-?(?:[A-Z]{0,3}\p{Sc}|[A-Z]{3}\x{00a0})([0-9][0-9,]*(?:\.[0-9]+)?)$`)
	countPattern = regexp.MustCompile(`^-?([0-9][0-9,]*(?:\.[0-9]+)?)(?: (HC|points|credits?))?$`)

	// DeepSeek's text puts a minus sign after the symbol, unlike every other provider.
	deepSeekPattern = regexp.MustCompile(`^([$¥][0-9]+\.[0-9]{2}) \(Paid: ([$¥]-?[0-9]+\.[0-9]{2}) / Granted: ([$¥]-?[0-9]+\.[0-9]{2})\)$`)
	// Win-CodexBar names the currency; any other pairing has a guessed symbol.
	deepSeekLoginPattern = regexp.MustCompile(`^(?:USD balance: \$|(?:CNY|RMB) balance: ¥)-?[0-9]+\.[0-9]{2}$`)
	zeroPattern          = regexp.MustCompile(`0(?:\.0+)?`)

	// MiMo's breakdown, and the two ways Venice words a usable or blocked balance.
	paidGrantedPattern     = regexp.MustCompile(`^(\S+) \(Paid: (\S+) / Granted: (\S+)\)$`)
	veniceRemainingPattern = regexp.MustCompile(`^(?:(\$[0-9]+\.[0-9]{2}) USD|(DIEM [0-9]+\.[0-9]{2})) remaining$`)
	diemPattern            = regexp.MustCompile(`^DIEM (-?)([0-9]+\.[0-9]{2})$`)

	deepInfraPattern = regexp.MustCompile(`^(?:(Suspended(?:: (?s:.+))?) · )?(\S+) (owed|available) · (\S+) spent this month$`)
)

const (
	deepSeekEmptySuffix = " — add credits at platform.deepseek.com"
	deepSeekUnusable    = "Balance unavailable for API calls"

	veniceUnusable = "Balance unavailable for API calls"
	veniceEmpty    = "No Venice API balance available"
)

type cbDetailSection struct {
	Title string        `json:"title"`
	Rows  []cbDetailRow `json:"rows"`
}

type cbDetailRow struct {
	Label          string  `json:"label"`
	Value          string  `json:"value"`
	SecondaryValue string  `json:"secondaryValue"`
	UsageValue     float64 `json:"usageValue"`
}

func (r cbDetailRow) balanceRow(prefix string) balanceRow {
	value := r.Value
	if r.SecondaryValue != "" {
		value += " · " + r.SecondaryValue
	}
	return balanceRow{prefix + r.Label, value}
}

// exhaustedUsage turns a provider error that states an empty balance into a
// reading, so it replaces an earlier one instead of retaining it.
func (e cbEntry) exhaustedUsage(now time.Time) *ProviderUsage {
	message := exhaustedErrors[e.Provider]
	if message == "" || e.Error == nil || e.Error.Message != message {
		return nil
	}
	return &ProviderUsage{Provider: e.Provider, Source: e.Source, Windows: []UtilizationWindow{}, FetchedAt: now,
		balance: &providerBalance{Status: balanceEmpty, Note: message}}
}

// balance returns nil unless the provider's text matches a known format, which
// leaves the entry displayed exactly as CodexBar reported it.
func (e cbEntry) balance() *providerBalance {
	balance := e.readBalance()
	if balance != nil && balance.Status == balanceEmpty && invoicedBalances[e.Provider] {
		balance.Status = balanceAvailable
	}
	return balance
}

func (e cbEntry) readBalance() *providerBalance {
	u := e.Usage
	switch e.Provider {
	case "venice":
		return markRepeatsPlan(u.veniceBalance())
	case "deepseek":
		return markRepeatsPlan(u.deepSeekBalance())
	case "deepinfra":
		// Win-CodexBar's percentage is spend against this limit when one is set.
		var cost struct {
			Limit float64 `json:"limit"`
		}
		if json.Unmarshal(e.Cost, &cost) == nil && cost.Limit > 0 {
			return nil
		}
		return markRepeatsPlan(u.deepInfraBalance())
	}
	if unit, ok := identityBalances[e.Provider]; ok {
		text, found := strings.CutPrefix(u.planName(), "Balance: ")
		if !found {
			return nil
		}
		text, note, _ := strings.Cut(text, " · ")
		balance := newBalance(text, unit, note, nil)
		if e.Provider == "poe" && balance != nil && balance.Status == balanceEmpty {
			// Win-CodexBar rounds to whole points, and adds the exact balance to
			// the usage history when there is one.
			var cost struct {
				Currency string  `json:"currency_code"`
				Balance  float64 `json:"balance"`
			}
			if json.Unmarshal(e.Cost, &cost) == nil && cost.Currency == unitPoints && cost.Balance > 0 {
				balance.markBelow("1")
			}
		}
		return markRepeatsPlan(balance)
	}
	if e.Provider == "openrouter" && u.Primary != nil {
		return markRepeatsPlan(u.openRouterPortBalance())
	}
	// A provider can also report real quota windows, such as Vercel's budgets.
	// abliteration.ai's only window is the used share of the same credits.
	if (u.Primary != nil && e.Provider != "abliteration") || u.Secondary != nil || u.Tertiary != nil || len(u.Extra) > 0 {
		return nil
	}
	if period, ok := costBalances[e.Provider]; ok {
		return u.costBalance(e.Provider, period)
	}
	source, ok := detailBalances[e.Provider]
	if !ok {
		return nil
	}
	var sections []cbDetailSection
	if json.Unmarshal(u.Details, &sections) != nil || hasUnreadQuota(e.Provider, u, sections) {
		return nil
	}
	for _, section := range sections {
		for i, row := range section.Rows {
			if row.Label != source.label {
				continue
			}
			var rows []balanceRow
			for j, other := range section.Rows {
				if j != i {
					rows = append(rows, other.balanceRow(""))
				}
			}
			value := row.Value
			switch e.Provider {
			case "mimo":
				if m := paidGrantedPattern.FindStringSubmatch(value); m != nil {
					value, rows = m[1], append([]balanceRow{{"Paid", m[2]}, {"Granted", m[3]}}, rows...)
				}
			case "xai", "zai":
				// These put a minus sign after the symbol.
				if unsigned, negative := strings.CutPrefix(strings.TrimLeft(value, "$¥"), "-"); negative {
					value = "-" + value[:len(value)-len(unsigned)-1] + unsigned
				}
			}
			balance := newBalance(value, source.unit, row.SecondaryValue, rows)
			if balance == nil {
				return nil
			}
			if balance.Status == balanceEmpty && (row.UsageValue > 0 || (u.Primary != nil && u.Primary.UsedPercent < 100)) {
				balance.markBelow("0.01")
			}
			switch e.Provider {
			case "openrouter":
				balance.repeatsPlan = true
			case "vercel":
				balance.addTokenPass(sections)
			case "lithosai":
				if slices.Contains(rows, balanceRow{"Account status", "On hold"}) {
					balance.Status = balanceUnusable
				}
			}
			return balance
		}
	}
	return nil
}

// markRepeatsPlan flags a balance whose amount CodexBar also writes into the plan.
// The display then shows the amount in place of that plan.
func markRepeatsPlan(b *providerBalance) *providerBalance {
	if b != nil {
		b.repeatsPlan = true
	}
	return b
}

// hasUnreadQuota reports whether a reading without quota windows still points to
// a key limit or plan, which the balance must not stand in for.
func hasUnreadQuota(provider string, u *cbUsage, sections []cbDetailSection) bool {
	has := func(label, value string) bool {
		return slices.ContainsFunc(sections, func(section cbDetailSection) bool {
			return slices.ContainsFunc(section.Rows, func(row cbDetailRow) bool {
				return row.Label == label && (value == "" || row.Value == value)
			})
		})
	}
	switch provider {
	case "openrouter":
		return !has("API key limit", "No limit configured")
	case "morse":
		return has("Limit", "")
	case "zai":
		return u.planName() != ""
	}
	return false
}

// costBalance formats an amount CodexBar reports as a number.
func (u *cbUsage) costBalance(provider, period string) *providerBalance {
	var cost struct {
		Used     *float64 `json:"used"`
		Limit    float64  `json:"limit"`
		Balance  *float64 `json:"balance"`
		Currency string   `json:"currencyCode"`
		Period   string   `json:"period"`
	}
	if json.Unmarshal(u.ProviderCost, &cost) != nil || cost.Period != period || cost.Limit != 0 || cost.Used == nil {
		return nil
	}
	value := cost.Balance
	var rows []balanceRow
	if provider == "soniox" {
		// No balance means the account is invoiced.
		rows = []balanceRow{{"Spent this month", formatMoney(*cost.Used, cost.Currency)}}
	} else if value == nil {
		value = cost.Used
	}
	if value == nil {
		return nil
	}
	balance := newBalance(formatMoney(*value, cost.Currency), unitMoney, "", rows)
	if balance != nil && balance.Status == balanceEmpty && *value > 0 {
		balance.markBelow("0.01")
	}
	return balance
}

// formatMoney matches CodexBar's en_US style: a dollar sign for USD, and the
// currency code for anything else.
func formatMoney(value float64, currency string) string {
	digits := strconv.FormatFloat(math.Abs(value), 'f', 2, 64)
	for i := len(digits) - len(".00") - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	symbol := "$"
	if currency != "USD" {
		symbol = currency + "\u00a0"
	}
	if value < 0 && strings.ContainsAny(digits, "123456789") {
		symbol = "-" + symbol
	}
	return symbol + digits
}

// markBelow corrects a positive balance that CodexBar rounded down to zero.
func (b *providerBalance) markBelow(limit string) {
	b.Amount = "<" + zeroPattern.ReplaceAllString(b.Amount, limit)
	b.Status = balanceAvailable
}

// addTokenPass lists Vercel's separate Token Pass credit. An empty team balance
// is not exhaustion unless that credit is known to be gone too.
func (b *providerBalance) addTokenPass(sections []cbDetailSection) {
	for _, section := range sections {
		if section.Title != "Token Pass" {
			continue
		}
		for _, row := range section.Rows {
			b.Rows = append(b.Rows, row.balanceRow("Token Pass: "))
			if row.Label == "Remaining credit" {
				if _, positive, ok := parseBalanceAmount(row.Value, unitMoney); positive || !ok {
					b.Status = balanceAvailable
				}
			}
		}
	}
}

func newBalance(text, unit, note string, rows []balanceRow) *providerBalance {
	amount, positive, ok := parseBalanceAmount(text, unit)
	if !ok {
		return nil
	}
	status := balanceAvailable
	if !positive {
		status = balanceEmpty
	}
	return &providerBalance{Amount: amount, Status: status, Note: note, Rows: rows}
}

func parseBalanceAmount(text, unit string) (amount string, positive, ok bool) {
	pattern := countPattern
	if unit == unitMoney {
		pattern = moneyPattern
	}
	value, less := strings.CutPrefix(text, "Less than ")
	match := pattern.FindStringSubmatch(value)
	if match == nil {
		return "", false, false
	}
	if unit != unitMoney {
		switch reported := match[2]; {
		case reported == "" && unit == unitCredits:
			value += " credits"
		case strings.TrimSuffix(reported, "s") != strings.TrimSuffix(unit, "s"):
			return "", false, false
		}
	}
	if less {
		value = "<" + value
	}
	return value, !strings.HasPrefix(value, "-") && strings.ContainsAny(match[1], "123456789"), true
}

// deepSeekBalance reads the balance CodexBar puts in the primary window's reset
// text, where 0% means usable and 100% means empty or unusable.
func (u *cbUsage) deepSeekBalance() *providerBalance {
	w := u.Primary
	if w == nil {
		return nil
	}
	var balance *providerBalance
	if w.UsedPercent >= 100 {
		if w.ResetDescription == deepSeekUnusable {
			balance = &providerBalance{Status: balanceUnusable, Note: deepSeekUnusable}
			if login := u.planName(); deepSeekLoginPattern.MatchString(login) {
				_, balance.Amount, _ = strings.Cut(login, " balance: ")
			}
		} else if amount, found := strings.CutSuffix(w.ResetDescription, deepSeekEmptySuffix); found && moneyPattern.MatchString(amount) {
			balance = &providerBalance{Amount: amount, Status: balanceEmpty, Note: "Add credits at platform.deepseek.com"}
		}
	} else if m := deepSeekPattern.FindStringSubmatch(w.ResetDescription); m != nil && w.UsedPercent == 0 {
		balance = &providerBalance{Amount: m[1], Status: balanceAvailable, Rows: []balanceRow{{"Paid", m[2]}, {"Granted", m[3]}}}
		if !strings.ContainsAny(m[1], "123456789") {
			// CodexBar reports a true zero as 100%.
			balance.markBelow("0.01")
		}
	}
	if balance == nil {
		return nil
	}
	// Win-CodexBar adds token and request counts as 0% windows.
	for _, extra := range u.Extra {
		if extra.Window != nil && extra.Title != "" && extra.Window.ResetDescription != "" {
			balance.Rows = append(balance.Rows, balanceRow{extra.Title, extra.Window.ResetDescription})
		}
	}
	return balance
}

// veniceBalance leaves Venice's DIEM epoch allocation, a real quota, as a window.
func (u *cbUsage) veniceBalance() *providerBalance {
	w := u.Primary
	if w == nil || u.Secondary != nil || u.Tertiary != nil || len(u.Extra) > 0 {
		return nil
	}
	text := w.ResetDescription
	if w.UsedPercent == 0 {
		m := veniceRemainingPattern.FindStringSubmatch(text)
		if m == nil {
			return nil
		}
		balance := &providerBalance{Amount: m[1] + m[2], Status: balanceAvailable}
		if !strings.ContainsAny(text, "123456789") {
			balance.markBelow("0.01")
		}
		return balance
	}
	if w.UsedPercent < 100 {
		return nil
	}
	switch text {
	case veniceUnusable:
		return &providerBalance{Status: balanceUnusable, Note: veniceUnusable}
	case veniceEmpty:
		return &providerBalance{Status: balanceEmpty, Note: veniceEmpty}
	}
	// Venice blocks API calls here, whatever is left.
	balance := newBalance(text, unitMoney, "", nil)
	if m := diemPattern.FindStringSubmatch(text); m != nil {
		balance = &providerBalance{Amount: text, Status: balanceEmpty}
		if m[1] == "" && strings.ContainsAny(m[2], "123456789") {
			balance.Status = balanceAvailable
		}
	}
	if balance != nil && balance.Status == balanceAvailable {
		balance.Status, balance.Note = balanceUnusable, veniceUnusable
	}
	return balance
}

// openRouterPortBalance reads Win-CodexBar's OpenRouter, whose first window is
// the used share of all credits ever bought. A second one is the key's own cap.
func (u *cbUsage) openRouterPortBalance() *providerBalance {
	text, found := strings.CutSuffix(u.Primary.ResetDescription, " remaining")
	if !found || u.Secondary != nil || u.Tertiary != nil {
		return nil
	}
	var rows []balanceRow
	for _, extra := range u.Extra {
		if extra.Window != nil && extra.Title != "" && extra.Window.ResetDescription != "" {
			rows = append(rows, balanceRow{extra.Title, extra.Window.ResetDescription})
		}
	}
	balance := newBalance(text, unitMoney, "", rows)
	// The port rounds to cents. A share of 0% means no credit was ever bought.
	if balance != nil && balance.Status == balanceEmpty && u.Primary.UsedPercent > 0 && u.Primary.UsedPercent < 100 {
		balance.markBelow("0.01")
	}
	return balance
}

func (u *cbUsage) deepInfraBalance() *providerBalance {
	w := u.Primary
	if w == nil || (w.UsedPercent != 0 && w.UsedPercent != 100) {
		return nil
	}
	m := deepInfraPattern.FindStringSubmatch(w.ResetDescription)
	if m == nil || !moneyPattern.MatchString(m[4]) {
		return nil
	}
	balance := newBalance(m[2], unitMoney, m[1], []balanceRow{{"Spent this month", m[4]}})
	if balance == nil {
		return nil
	}
	owed := m[3] == "owed"
	if owed {
		balance.Amount += " owed"
	} else if w.UsedPercent == 0 && balance.Status == balanceEmpty {
		// CodexBar reports a true zero as 100%.
		balance.markBelow("0.01")
	}
	if w.UsedPercent == 100 {
		switch {
		case m[1] != "":
			balance.Status = balanceUnusable
		case owed:
			balance.Status = balanceEmpty
		case balance.Status == balanceAvailable:
			balance.Status = balanceUnusable
		}
	}
	return balance
}
