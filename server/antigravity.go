package main

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	antigravitySummaryPrefix = "antigravity-quota-summary-"
	geminiQuotaID            = "gemini"
	partnerQuotaID           = "3p"
)

type antigravityQuotaGroup struct {
	Label  string              `json:"label"`
	Models []string            `json:"models,omitempty"`
	Limits []UtilizationWindow `json:"limits"`
}

type antigravityQuotaReading struct {
	UtilizationPct float64   `json:"utilization_pct"`
	ResetAt        time.Time `json:"reset_at,omitzero"`
}

var antigravityGeminiLabel = regexp.MustCompile(`(?i)^Gemini\b`)

func (u *ProviderUsage) antigravityLastReading(previous ProviderUsage, now time.Time) *antigravityQuotaReading {
	// The compact display uses the highest reported percentage among active limits.
	var peak *UtilizationWindow
	geminiReported := false
	for _, group := range u.AntigravityQuotaGroups {
		isGemini := antigravityGeminiLabel.MatchString(group.Label)
		for i := range group.Limits {
			limit := &group.Limits[i]
			if limit.UsageUnknown {
				continue
			}
			geminiReported = geminiReported || isGemini
			if (limit.ResetAt.IsZero() || now.Before(limit.ResetAt)) && (peak == nil || limit.UtilizationPct > peak.UtilizationPct) {
				peak = limit
			}
		}
	}
	if geminiReported {
		if peak == nil {
			return nil
		}
		return &antigravityQuotaReading{UtilizationPct: peak.UtilizationPct, ResetAt: peak.ResetAt}
	}

	last := previous.AntigravityLastReported
	if last == nil || u.Source != previous.Source || u.Plan != previous.Plan ||
		u.accountID != previous.accountID || u.accountEmail != previous.accountEmail ||
		(!last.ResetAt.IsZero() && !now.Before(last.ResetAt)) {
		return nil
	}
	return last
}

func (u *cbUsage) antigravityQuotaGroups() []*antigravityQuotaGroup {
	gemini := &antigravityQuotaGroup{Label: "Gemini"}
	partner := &antigravityQuotaGroup{Label: "Claude + GPT"}
	groups := []*antigravityQuotaGroup{gemini, partner}
	byID := map[string]*antigravityQuotaGroup{geminiQuotaID: gemini, partnerQuotaID: partner}
	modelBalances := make(map[string]UtilizationWindow)
	hasSummary := false

	for _, extra := range u.Extra {
		if extra.Window == nil {
			continue
		}
		if bucket, ok := strings.CutPrefix(extra.ID, antigravitySummaryPrefix); ok {
			hasSummary = true
			id, label, cadence := antigravityBucket(bucket, extra.Title, extra.Window.WindowMinutes)
			group := byID[id]
			if group == nil {
				group = &antigravityQuotaGroup{Label: label}
				byID[id] = group
				groups = append(groups, group)
			}
			group.Limits = append(group.Limits, extra.antigravityLimit(cadence))
			continue
		}
		id, model := antigravityModel(extra)
		group := byID[id]
		if group == nil {
			continue
		}
		if model != "" && !slices.Contains(group.Models, model) {
			group.Models = append(group.Models, model)
		}
		limit := extra.antigravityLimit(antigravityCadence(extra.Window.WindowMinutes))
		previous, exists := modelBalances[id]
		if !exists || !limit.UsageUnknown && (previous.UsageUnknown || limit.UtilizationPct > previous.UtilizationPct) {
			modelBalances[id] = limit
		}
	}

	if !hasSummary {
		u.useLegacyAntigravityBalances(gemini, partner, modelBalances)
	}
	for _, group := range groups {
		// Shorter limits come first (5-hour before weekly).
		slices.SortStableFunc(group.Limits, func(a, b UtilizationWindow) int {
			da, db := antigravityLimitDuration(a), antigravityLimitDuration(b)
			switch {
			case da < db:
				return -1
			case da > db:
				return 1
			default:
				return 0
			}
		})
	}
	return slices.DeleteFunc(groups, func(group *antigravityQuotaGroup) bool { return len(group.Limits) == 0 })
}

func antigravityLimitDuration(w UtilizationWindow) int64 {
	if w.WindowSeconds != nil && *w.WindowSeconds > 0 {
		return *w.WindowSeconds
	}
	switch strings.ToLower(w.Label) {
	case "5-hour":
		return 5 * 60 * 60
	case "weekly":
		return 7 * 24 * 60 * 60
	default:
		return 1 << 62
	}
}

func (u *cbUsage) useLegacyAntigravityBalances(gemini, partner *antigravityQuotaGroup, balances map[string]UtilizationWindow) {
	// Swift's legacy slots are Gemini and Claude/GPT respectively. The older
	// Windows adapter selects primary from several families and uses secondary
	// for Gemini Pro. Use its named model rows to identify the pools.
	port := u.Primary != nil && u.Primary.snakeCase || u.Secondary != nil && u.Secondary.snakeCase
	for _, group := range []struct {
		quota *antigravityQuotaGroup
		id    string
		slot  *cbWindow
	}{{gemini, geminiQuotaID, u.Primary}, {partner, partnerQuotaID, u.Secondary}} {
		balance, reported := balances[group.id]
		slot := group.slot
		if port {
			slot = nil
			if group.id == geminiQuotaID && (!reported || balance.UsageUnknown) {
				slot = u.Secondary
			}
		}
		if slot != nil && (slot.usageReported || !reported) {
			balance = cbExtra{Window: slot}.antigravityLimit(antigravityCadence(slot.WindowMinutes))
			reported = true
		}
		if reported {
			group.quota.Limits = []UtilizationWindow{balance}
		}
	}
}

func (extra cbExtra) antigravityLimit(label string) UtilizationWindow {
	window := extra.Window.toWindow(label)
	if window.ResetAt.IsZero() {
		// Win-CodexBar can put its RFC3339 reset time in the description.
		window.ResetAt = parseTimeOr(window.ResetDescription, time.Time{})
	}
	window.UsageUnknown = !extra.Window.usageReported ||
		extra.UsageKnown != nil && !*extra.UsageKnown ||
		extra.UsageKnownPort != nil && !*extra.UsageKnownPort
	return window
}

func antigravityCadence(minutes int) string {
	switch minutes {
	case 300:
		return "5-hour"
	case 10080:
		return "Weekly"
	default:
		return "Reported limit"
	}
}

func antigravityBucket(bucket, title string, minutes int) (groupID, groupLabel, cadence string) {
	id := strings.TrimSuffix(strings.ReplaceAll(strings.ToLower(bucket), "_", "-"), " limit")
	groupID = id
	cadence = antigravityCadence(minutes)
	for _, ending := range []string{"-weekly", "-5-hour", "-five-hour", "-five hour", "-5h", "-session"} {
		if group, ok := strings.CutSuffix(id, ending); ok {
			groupID = group
			if cadence == "Reported limit" {
				cadence = "5-hour"
				if ending == "-weekly" {
					cadence = "Weekly"
				}
			}
			break
		}
	}
	groupLabel = strings.TrimSpace(title)
	if suffix := " " + strings.ToLower(cadence); strings.HasSuffix(strings.ToLower(groupLabel), suffix) {
		groupLabel = groupLabel[:len(groupLabel)-len(suffix)]
	}
	// The Windows adapter flattens versioned Gemini group titles. Use the
	// bucket identity to retain a label for its independent limit.
	if groupLabel == "" || groupLabel == "Gemini" && groupID != geminiQuotaID {
		groupLabel = strings.ReplaceAll(groupID, "-", " ")
	}
	return groupID, groupLabel, cadence
}

func antigravityModel(extra cbExtra) (id, model string) {
	switch extra.ID {
	case "antigravity-gemini":
		return geminiQuotaID, ""
	case "antigravity-claude-gpt":
		return partnerQuotaID, ""
	}

	model = strings.TrimSpace(extra.Title)
	if name, level, ok := strings.Cut(model, " ("); ok {
		switch strings.ToLower(level) {
		case "low)", "medium)", "high)", "xhigh)", "extra)", "extra high)", "thinking)":
			model = name
		}
	}
	lower := strings.ToLower(model)
	switch {
	case strings.HasPrefix(lower, "gemini "):
		return geminiQuotaID, model
	case strings.HasPrefix(lower, "claude "), strings.HasPrefix(lower, "gpt-"), strings.HasPrefix(lower, "gpt "):
		return partnerQuotaID, model
	default:
		return "", ""
	}
}
