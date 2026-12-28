package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kdlbs/kandev/pluginsdk"
)

func TestSessionProviderWebhookNamesTheProviderWithoutReadingUsage(t *testing.T) {
	p := newTestPlugin(t, map[string]any{}, []pluginsdk.Session{{ID: "s1", TaskID: "t1", AgentDisplayName: "Claude"}},
		func(context.Context, string, ...string) ([]byte, error) {
			t.Fatal("no provider may be queried")
			return nil, nil
		})
	for query, want := range map[string]string{
		"task_id=t1&active=s1":    `{"provider":"claude"}`,
		"task_id=t1&active=other": `{"provider":""}`,
	} {
		resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeySessionProvider, query))
		require.NoError(t, err)
		require.JSONEq(t, want, string(resp.Body))
	}
}
