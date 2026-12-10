package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	providerGo         = "opencode-go"
	providerZen        = "opencode"
	providerOpenRouter = "openrouter"
	providerLLMGateway = "llmgateway"
)

type usageGET func(context.Context, string, string, any) error

func getUsageJSON(ctx context.Context, endpoint, key string, result any) error {
	ctx, cancel := context.WithTimeout(ctx, perProviderTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("invalid provider usage endpoint")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("provider usage request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("provider usage returned HTTP %d", res.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(result); err != nil {
		return errors.New("provider usage response is invalid")
	}
	return nil
}

type providerUsageCredential struct {
	key     string
	account string
}

func defaultOpenCodeUsageCredentials() map[string]providerUsageCredential {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	root := os.Getenv("XDG_DATA_HOME")
	account := "configured"
	if root == "" {
		root = filepath.Join(home, ".local", "share")
		account = "default"
	}
	data, err := os.ReadFile(filepath.Join(root, "opencode", "auth.json"))
	if err != nil {
		return nil
	}
	entries := make(map[string]struct{ Type, Key string })
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil
	}
	result := make(map[string]providerUsageCredential)
	for _, id := range []string{providerGo, providerZen, providerOpenRouter, providerLLMGateway} {
		entry := entries[id]
		if entry.Type == "api" && strings.TrimSpace(entry.Key) != "" {
			result[id] = providerUsageCredential{key: entry.Key, account: account}
		}
	}
	return result
}

func (p *plugin) appendAdditionalUsage(ctx context.Context, cfg map[string]any, report *AllProvidersReport) {
	credentials := defaultOpenCodeUsageCredentials()
	type source struct {
		id    string
		env   string
		fetch func(context.Context, usageGET, string, time.Time) (ProviderUsage, error)
	}
	sources := []source{
		{providerGo, "OPENCODE_GO_API_KEY", fetchOpenCodeGoUsage},
		{providerZen, "OPENCODE_API_KEY", fetchOpenCodeZenModels},
		{providerOpenRouter, "OPENROUTER_API_KEY", fetchOpenRouterUsage},
		{providerLLMGateway, "LLMGATEWAY_API_KEY", fetchLLMGatewayUsage},
	}
	var workers sync.WaitGroup
	rows := make([]ProviderUsage, len(sources))
	failures := make([]error, len(sources))
	for i, source := range sources {
		if providerDisabled(cfg, source.id) {
			continue
		}
		auth := credentials[source.id]
		if key := strings.TrimSpace(os.Getenv(source.env)); key != "" {
			auth = providerUsageCredential{key: key, account: "configured"}
		}
		if auth.key == "" && (source.id != providerZen || !slices.Contains(parseProviderList(trimmedString(cfg["codexbar_providers"])), providerZen)) {
			continue
		}
		if auth.account == "" {
			auth.account = "public"
		}
		workers.Go(func() {
			rows[i], failures[i] = source.fetch(ctx, getUsageJSON, auth.key, p.now())
			rows[i].hostAccount = auth.account
		})
	}
	workers.Wait()
	for i, row := range rows {
		if err := failures[i]; err != nil {
			report.Unavailable = append(report.Unavailable, ProviderError{
				Provider: sources[i].id, Kind: "provider_unavailable", Message: err.Error(),
			})
		} else if row.Provider != "" {
			report.Providers = slices.DeleteFunc(report.Providers, func(prior ProviderUsage) bool { return prior.Provider == row.Provider })
			report.Providers = append(report.Providers, row)
		}
	}
}

type openCodeUsageMeter struct {
	Percent  *float64  `json:"percent"`
	ResetsAt time.Time `json:"resetsAt"`
}

type openCodeCatalog struct {
	Data []struct {
		ID   string `json:"id"`
		Cost *struct {
			Input  float64 `json:"input"`
			Output float64 `json:"output"`
		} `json:"cost"`
	} `json:"data"`
}

func fetchOpenCodeGoUsage(ctx context.Context, get usageGET, key string, at time.Time) (ProviderUsage, error) {
	var response struct {
		Usage map[string]openCodeUsageMeter `json:"usage"`
	}
	if err := get(ctx, "https://opencode.ai/inference/go/v1/usage", key, &response); err != nil {
		return ProviderUsage{}, err
	}
	if len(response.Usage) == 0 {
		return ProviderUsage{}, errors.New("OpenCode Go returned no usage meters")
	}
	var modelList openCodeCatalog
	_ = get(ctx, "https://opencode.ai/inference/go/v1/models", "", &modelList)
	var paid []string
	for _, model := range modelList.Data {
		if model.ID != "" && model.Cost != nil && (model.Cost.Input > 0 || model.Cost.Output > 0) {
			paid = append(paid, model.ID)
		}
	}
	row := ProviderUsage{Provider: providerGo, FetchedAt: at, Source: "api", Windows: []UtilizationWindow{}}
	for _, id := range []string{"rolling", "weekly", "monthly"} {
		meter, ok := response.Usage[id]
		if !ok || meter.Percent == nil || *meter.Percent < 0 || *meter.Percent > 100 {
			continue
		}
		row.Windows = append(row.Windows, UtilizationWindow{
			Label: id, UtilizationPct: *meter.Percent, ResetAt: meter.ResetsAt,
			Scoped: true, hostModels: paid,
		})
	}
	return row, nil
}

func fetchOpenCodeZenModels(ctx context.Context, get usageGET, _ string, at time.Time) (ProviderUsage, error) {
	var catalog openCodeCatalog
	if err := get(ctx, "https://opencode.ai/zen/v1/models", "", &catalog); err != nil {
		return ProviderUsage{}, err
	}
	free := 0
	for _, entry := range catalog.Data {
		if strings.HasSuffix(entry.ID, "-free") || (entry.Cost != nil && entry.Cost.Input == 0 && entry.Cost.Output == 0) {
			free++
		}
	}
	return ProviderUsage{
		Provider: providerZen, FetchedAt: at, Source: "api", Windows: []UtilizationWindow{},
		Detail: fmt.Sprintf("%d free models in the Zen catalog", free),
	}, nil
}

func fetchOpenRouterUsage(ctx context.Context, get usageGET, key string, at time.Time) (ProviderUsage, error) {
	var response struct {
		Data *struct {
			Usage     *float64 `json:"usage"`
			Limit     *float64 `json:"limit"`
			Remaining *float64 `json:"limit_remaining"`
			Reset     string   `json:"limit_reset"`
		} `json:"data"`
	}
	if err := get(ctx, "https://openrouter.ai/api/v1/key", key, &response); err != nil {
		return ProviderUsage{}, err
	}
	if response.Data == nil || response.Data.Usage == nil {
		return ProviderUsage{}, errors.New("OpenRouter returned no key usage")
	}
	data := response.Data
	row := ProviderUsage{Provider: providerOpenRouter, FetchedAt: at, Source: "api", Windows: []UtilizationWindow{}}
	row.ExtraUsage = &UsageSpend{Used: *data.Usage, Limit: data.Limit, Currency: "USD"}
	if data.Limit != nil && data.Remaining != nil {
		row.Windows = appendSpendWindow(row.Windows, "Key spend", *data.Limit-*data.Remaining, *data.Limit, openRouterReset(at, data.Reset), false)
	}
	return row, nil
}

func openRouterReset(at time.Time, period string) time.Time {
	at = at.UTC()
	midnight := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	switch period {
	case "daily":
		return midnight.AddDate(0, 0, 1)
	case "weekly":
		days := (int(time.Monday)-int(at.Weekday())+6)%7 + 1
		return midnight.AddDate(0, 0, days)
	case "monthly":
		return time.Date(at.Year(), at.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	default:
		return time.Time{}
	}
}

func fetchLLMGatewayUsage(ctx context.Context, get usageGET, key string, at time.Time) (ProviderUsage, error) {
	var response struct {
		Data *struct {
			Usage        string    `json:"usage"`
			Limit        string    `json:"limit"`
			Plan         string    `json:"devPlan"`
			DailyUsed    string    `json:"devPlanDailyCreditsUsed"`
			DailyLimit   string    `json:"devPlanDailyLimit"`
			DailyReset   time.Time `json:"devPlanDayResetsAt"`
			WeeklyUsed   string    `json:"devPlanPremiumCreditsUsed"`
			WeeklyLimit  string    `json:"devPlanPremiumWeeklyLimit"`
			WeeklyReset  time.Time `json:"devPlanPremiumWeekResetsAt"`
			MonthlyUsed  string    `json:"devPlanCreditsUsed"`
			MonthlyLimit string    `json:"devPlanCreditsLimit"`
		} `json:"data"`
	}
	if err := get(ctx, "https://api.llmgateway.io/v1/key", key, &response); err != nil {
		return ProviderUsage{}, err
	}
	if response.Data == nil {
		return ProviderUsage{}, errors.New("LLM Gateway returned no key usage")
	}
	data := response.Data
	row := ProviderUsage{Provider: providerLLMGateway, FetchedAt: at, Source: "api", Plan: data.Plan, Windows: []UtilizationWindow{}}
	row.Windows = appendGatewayMeter(row.Windows, "Key spend", data.Usage, data.Limit, time.Time{}, false)
	row.Windows = appendGatewayMeter(row.Windows, "Daily", data.DailyUsed, data.DailyLimit, data.DailyReset, false)
	row.Windows = appendGatewayMeter(row.Windows, "Premium weekly", data.WeeklyUsed, data.WeeklyLimit, data.WeeklyReset, true)
	row.Windows = appendGatewayMeter(row.Windows, "Monthly", data.MonthlyUsed, data.MonthlyLimit, time.Time{}, false)
	if used, err := strconv.ParseFloat(data.Usage, 64); err == nil && used >= 0 && !math.IsInf(used, 0) {
		row.ExtraUsage = &UsageSpend{Used: used, Currency: "USD"}
	}
	return row, nil
}

func appendGatewayMeter(windows []UtilizationWindow, id, usedRaw, limitRaw string, reset time.Time, scoped bool) []UtilizationWindow {
	used, usedErr := strconv.ParseFloat(usedRaw, 64)
	limit, limitErr := strconv.ParseFloat(limitRaw, 64)
	if usedErr != nil || limitErr != nil {
		return windows
	}
	return appendSpendWindow(windows, id, used, limit, reset, scoped)
}

func appendSpendWindow(windows []UtilizationWindow, id string, used, limit float64, reset time.Time, scoped bool) []UtilizationWindow {
	if !(used >= 0 && limit > 0) || math.IsInf(used, 0) || math.IsInf(limit, 0) {
		return windows
	}
	return append(windows, UtilizationWindow{
		Label: id, UtilizationPct: math.Min(100, 100*used/limit), ResetAt: reset, Scoped: scoped,
		hostUsed: &used, hostLimit: &limit,
	})
}
