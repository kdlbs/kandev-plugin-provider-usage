package main

import (
	"context"
	"time"

	"github.com/kdlbs/kandev/pluginsdk"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const hostUsageLifetime = 15 * time.Minute

func (p *plugin) reportHostUsage(ctx context.Context, report *pluginsdk.ProviderUsageSnapshot) {
	reporter, ok := p.Host().(pluginsdk.ProviderUsageHost)
	if !ok {
		return
	}
	// A disabled or older host can decline capability calls. The shared
	// snapshot still serves the settings panel and agent tool.
	call, cancel := context.WithTimeout(ctx, perProviderTimeout)
	defer cancel()
	_ = reporter.ReportProviderUsage(call, report)
}

func hostUsageSnapshot(report *AllProvidersReport, now time.Time) *pluginsdk.ProviderUsageSnapshot {
	snapshot := &pluginsdk.ProviderUsageSnapshot{}
	for _, row := range report.Providers {
		account := row.hostAccount
		if account == "" {
			continue
		}
		expiry := row.FetchedAt.Add(hostUsageLifetime)
		if row.FetchedAt.IsZero() || !expiry.After(now) {
			continue
		}
		observation := &pluginsdk.ProviderUsageObservation{
			ProviderId: row.Provider, AccountKey: account, AvailabilityState: "available",
			FetchedAt: timestamppb.New(row.FetchedAt), ExpiresAt: timestamppb.New(expiry),
		}
		for index, window := range row.Windows {
			if normalized := normalizeHostUsageWindow(index, window); normalized != nil {
				observation.Windows = append(observation.Windows, normalized)
			}
		}
		snapshot.Providers = append(snapshot.Providers, observation)
	}
	return snapshot
}

func normalizeHostUsageWindow(index int, window UtilizationWindow) *pluginsdk.ProviderUsageWindow {
	percent := window.UtilizationPct
	if window.Label == "" || window.UsageUnknown || !(percent >= 0 && percent <= 100) ||
		(window.Scoped && len(window.hostModels) == 0) {
		return nil
	}
	utilization := percent / 100
	out := &pluginsdk.ProviderUsageWindow{
		WindowId: stableWindowID(index, window), Utilization: &utilization, Used: window.hostUsed,
		Limit: window.hostLimit, Models: window.hostModels,
	}
	if !window.ResetAt.IsZero() {
		out.ResetsAt = timestamppb.New(window.ResetAt)
	}
	return out
}
