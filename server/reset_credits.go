package main

import (
	"encoding/json"
	"time"
)

const codexResetCreditsWindowID = "reset-credits"

// ResetCredits carries only display data. An absent count is different from
// zero: Win-CodexBar supplies a human summary and the next expiry instead of an
// inventory. Credit IDs and redemption metadata are deliberately not exposed.
type ResetCredits struct {
	AvailableCount *int          `json:"available_count,omitempty"`
	Credits        []ResetCredit `json:"credits,omitempty"`
	Summary        string        `json:"summary,omitempty"`
	NextExpiresAt  time.Time     `json:"next_expires_at,omitzero"`
}

type ResetCredit struct {
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expires_at,omitzero"`
}

// ompExpiry parses the ISO 8601 forms that omp accepts, or returns zero. Like
// omp, it reads a time without a zone as local time, but a date alone as UTC.
func ompExpiry(s string) time.Time {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04Z07:00", "2006-01-02T15:04Z0700", "2006-01-02T15:04:05", "2006-01-02T15:04", time.DateOnly} {
		zone := time.Local
		if layout == time.DateOnly {
			zone = time.UTC
		}
		if t, err := time.ParseInLocation(layout, s, zone); err == nil && t.UTC().Year() <= 9999 { // JSON's limit
			return t.UTC()
		}
	}
	return time.Time{}
}

// ompMaxListedResets bounds the list. A larger count, such as an extension's
// stand-in for "unlimited", is shown without details.
const ompMaxListedResets = 100

// ompResetCredits reads the saved resets of one omp account. Like omp, it counts
// every reset that is not used up or expired, also one that cannot be used yet.
// Details are optional: resets that are counted but not listed have no known
// expiry. remaining drops those that expire later.
func ompResetCredits(raw json.RawMessage) *ResetCredits {
	var snapshot struct {
		AvailableCount *int `json:"availableCount"`
		Credits        []struct {
			Status         string `json:"status"`
			ExpiresAt      string `json:"expiresAt"`
			RemainingCount *int   `json:"remainingCount"` // absent for a single reset
		} `json:"credits"`
	}
	if json.Unmarshal(raw, &snapshot) != nil || snapshot.AvailableCount == nil || *snapshot.AvailableCount < 0 {
		return nil
	}
	out := &ResetCredits{AvailableCount: snapshot.AvailableCount}
	if *snapshot.AvailableCount > ompMaxListedResets {
		return out
	}
	for _, credit := range snapshot.Credits {
		if credit.Status == "redeemed" || credit.Status == "expired" {
			continue
		}
		expires := ompExpiry(credit.ExpiresAt)
		count := 1
		if credit.RemainingCount != nil {
			count = min(*credit.RemainingCount, *snapshot.AvailableCount)
		}
		for range count {
			out.Credits = append(out.Credits, ResetCredit{Status: "available", ExpiresAt: expires})
		}
	}
	if len(snapshot.Credits) > 0 {
		for len(out.Credits) < *snapshot.AvailableCount {
			out.Credits = append(out.Credits, ResetCredit{Status: "available"})
		}
		left := len(out.Credits)
		out.AvailableCount = &left
	}
	return out
}

// remaining returns the resets that have not expired by now. A count without a
// list stays as it is.
func (r *ResetCredits) remaining(now time.Time) *ResetCredits {
	if r == nil || len(r.Credits) == 0 {
		return r
	}
	out := *r
	out.Credits = nil
	for _, credit := range r.Credits {
		if credit.ExpiresAt.IsZero() || credit.ExpiresAt.After(now) {
			out.Credits = append(out.Credits, credit)
		}
	}
	left := len(out.Credits)
	out.AvailableCount = &left
	return &out
}

func (u *cbUsage) resetCredits() *ResetCredits {
	if credits := parseResetCredits(u.ResetCredits); credits != nil {
		return credits
	}
	// The Windows port exposes reset credits as an informational extra window.
	// Keep its summary intact; extracting a number from prose would be brittle.
	for _, extra := range u.Extra {
		if extra.ID == codexResetCreditsWindowID && extra.Window != nil {
			return &ResetCredits{
				Summary:       extra.Window.ResetDescription,
				NextExpiresAt: parseTimeOr(extra.Window.ResetsAt, time.Time{}),
			}
		}
	}
	return nil
}

// Decode optional reset data separately so a malformed inventory never makes
// otherwise valid quota windows (or other providers) disappear.
func parseResetCredits(raw json.RawMessage) *ResetCredits {
	var snapshot struct {
		AvailableCount *int `json:"availableCount"`
		SnakeCount     *int `json:"available_count"`
		Credits        []struct {
			Status    string `json:"status"`
			ExpiresAt string `json:"expires_at"`
		} `json:"credits"`
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return nil
	}
	count := snapshot.AvailableCount
	if count == nil {
		count = snapshot.SnakeCount
	}
	if (count == nil && len(snapshot.Credits) == 0) || (count != nil && *count < 0) {
		return nil
	}
	out := &ResetCredits{AvailableCount: count}
	for _, credit := range snapshot.Credits {
		out.Credits = append(out.Credits, ResetCredit{
			Status:    credit.Status,
			ExpiresAt: parseTimeOr(credit.ExpiresAt, time.Time{}),
		})
	}
	return out
}
