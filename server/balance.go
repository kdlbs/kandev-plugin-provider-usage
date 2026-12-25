package main

import (
	"encoding/json"
	"regexp"
	"strings"
)

const (
	configKeyBalance = "display_balance"
	balanceModeBar   = "bar"

	balanceAvailable = "available"
	balanceEmpty     = "empty"
	balanceUnusable  = "unusable"
)

// providerBalance is an account balance in the wording CodexBar reports. The
// amount keeps CodexBar's own formatting, so no currency is ever inferred.
type providerBalance struct {
	Amount string       `json:"amount,omitempty"` // absent when CodexBar withholds it
	Status string       `json:"status"`
	Note   string       `json:"note,omitempty"`
	Rows   []balanceRow `json:"rows,omitempty"`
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
// v0.88.3 (Lumo, Tripo, Meshy, Higgsfield and SiliconFlow are v0.88.3 only).

// identityBalances report "Balance: <amount>" as their login method.
var identityBalances = map[string]string{"moonshot": unitMoney, "poe": unitPoints}

// detailBalances report the amount in a labelled row of usage.details.
var detailBalances = map[string]struct{ label, unit string }{
	"atlascloud":   {"Available balance", unitMoney},
	"fal":          {"Credit balance", unitMoney},
	"flora":        {"Available", unitMoney},
	"higgsfield":   {"Balance", unitCredits},
	"hyper":        {"Balance", unitHC},
	"linkup":       {"Credit balance", unitMoney},
	"lithosai":     {"Balance", unitMoney},
	"lumo":         {"Balance", unitCredits},
	"meshy":        {"Balance", unitCredits},
	"parallel":     {"Balance", unitMoney},
	"sailresearch": {"Credit balance", unitMoney},
	"siliconflow":  {"Balance", unitMoney},
	"sofya":        {"Available credits", unitCredits},
	"tinyapi":      {"Available credits", unitCredits},
	"tripo":        {"Balance", unitCredits},
	"vercel":       {"Available balance", unitMoney},
	"xapi":         {"Balance", unitMoney},
}

var (
	moneyPattern = regexp.MustCompile(`^-?(?:[A-Z]{0,3}\p{Sc}|[A-Z]{3}\x{00a0})([0-9][0-9,]*(?:\.[0-9]+)?)$`)
	countPattern = regexp.MustCompile(`^-?([0-9][0-9,]*(?:\.[0-9]+)?)(?: (HC|points|credits?))?$`)

	deepSeekPattern  = regexp.MustCompile(`^(\S+) \(Paid: (\S+) / Granted: (\S+)\)$`)
	deepInfraPattern = regexp.MustCompile(`^(?:(Suspended(?:: .+)?) · )?(\S+) (owed|available) · (\S+) spent this month$`)
)

const (
	deepSeekEmptySuffix = " — add credits at platform.deepseek.com"
	deepSeekUnusable    = "Balance unavailable for API calls"
)

// balance returns nil unless the provider's text matches a known format, which
// leaves the entry displayed exactly as CodexBar reported it.
func (e cbEntry) balance() *providerBalance {
	u := e.Usage
	switch e.Provider {
	case "deepseek":
		return u.deepSeekBalance()
	case "deepinfra":
		// Win-CodexBar's percentage is spend against this limit when one is set.
		var cost struct {
			Limit float64 `json:"limit"`
		}
		if json.Unmarshal(e.Cost, &cost) == nil && cost.Limit > 0 {
			return nil
		}
		return u.deepInfraBalance()
	}
	if unit, ok := identityBalances[e.Provider]; ok {
		text, found := strings.CutPrefix(u.planName(), "Balance: ")
		if !found {
			return nil
		}
		text, note, _ := strings.Cut(text, " · ")
		return newBalance(text, unit, note, nil)
	}
	source, ok := detailBalances[e.Provider]
	// A provider can also report real quota windows, such as Vercel's budgets.
	if !ok || u.Primary != nil || u.Secondary != nil || u.Tertiary != nil || len(u.Extra) > 0 {
		return nil
	}
	var sections []struct {
		Rows []balanceRow `json:"rows"`
	}
	if json.Unmarshal(u.Details, &sections) != nil {
		return nil
	}
	for _, section := range sections {
		for i, row := range section.Rows {
			if row.Label == source.label {
				rows := append(section.Rows[:i:i], section.Rows[i+1:]...)
				return newBalance(row.Value, source.unit, "", rows)
			}
		}
	}
	return nil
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
		} else if amount, found := strings.CutSuffix(w.ResetDescription, deepSeekEmptySuffix); found && moneyPattern.MatchString(amount) {
			balance = &providerBalance{Amount: amount, Status: balanceEmpty, Note: "Add credits at platform.deepseek.com"}
		}
	} else if m := deepSeekPattern.FindStringSubmatch(w.ResetDescription); m != nil && w.UsedPercent == 0 &&
		moneyPattern.MatchString(m[1]) && moneyPattern.MatchString(m[2]) && moneyPattern.MatchString(m[3]) {
		balance = &providerBalance{Amount: m[1], Status: balanceAvailable, Rows: []balanceRow{{"Paid", m[2]}, {"Granted", m[3]}}}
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
