package main

import (
	"encoding/json"
	"math"
)

func (e cbEntry) codexCreditsRemaining() *float64 {
	if len(e.Credits) == 0 {
		return winCodexCreditsRemaining(e.Cost)
	}
	var credits struct {
		Remaining            *float64 `json:"remaining"`
		BalanceReadSucceeded *bool    `json:"balanceReadSucceeded"`
		BalanceIsWorkspace   bool     `json:"balanceIsWorkspace"`
		CreditLimit          *struct {
			Remaining *float64 `json:"remaining"`
		} `json:"codexCreditLimit"`
	}
	if err := json.Unmarshal(e.Credits, &credits); err != nil || credits.Remaining == nil {
		return nil
	}
	// Older CodexBar payloads can supply a positive balance without the read flag.
	observed := *credits.Remaining > 0
	if credits.BalanceReadSucceeded != nil {
		observed = *credits.BalanceReadSucceeded
	}
	if !observed {
		return nil
	}
	// CodexBar treats a repeated individual cap remainder as allowance. A
	// separately fetched workspace balance has independent provenance.
	if limit := credits.CreditLimit; !credits.BalanceIsWorkspace && limit != nil && limit.Remaining != nil &&
		math.Abs(*credits.Remaining-*limit.Remaining) <= 0.0001 {
		return nil
	}
	return credits.Remaining
}

func winCodexCreditsRemaining(raw json.RawMessage) *float64 {
	var cost struct {
		Used     float64  `json:"used"`
		Limit    *float64 `json:"limit"`
		Currency string   `json:"currency_code"`
		Period   string   `json:"period"`
	}
	// Win-CodexBar v0.56.8 puts a balance in cost.used for its uncapped
	// Credits snapshot. An unread balance also serializes as zero.
	if err := json.Unmarshal(raw, &cost); err != nil || cost.Period != "Credits" ||
		cost.Currency != "USD" || cost.Limit != nil || cost.Used <= 0 {
		return nil
	}
	return &cost.Used
}
