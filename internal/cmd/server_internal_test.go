// Copyright (C) 2026 Yota Hamada
// SPDX-License-Identifier: GPL-3.0-or-later

package cmd

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The banner names the web UI URL, the setup step while no admin exists, and
// the DAGs directory. It never mentions a license or Dagu Console: this fork
// has neither, so the lines upstream offered only to a Community server whose
// license was not managed by the environment are gone.
func TestStartupBanner(t *testing.T) {
	const url = "http://localhost:8080"
	tests := []struct {
		name        string
		banner      startupBanner
		contains    []string
		notContains []string
	}{
		{
			name:   "FirstRun",
			banner: startupBanner{version: "v2.1.0", url: url, dagsDir: "/srv/dags", setupRequired: true},
			contains: []string{
				"Dagu v2.1.0 is ready",
				"Web UI:  " + url + "\n",
				"create the admin account at " + url + "/setup",
				"DAGs:    /srv/dags",
			},
		},
		{
			name:     "SetupDone",
			banner:   startupBanner{url: url, dagsDir: "/srv/dags"},
			contains: []string{"Web UI:  " + url + "\n"},
			notContains: []string{
				"Setup:",
				"Alerts:",
				"license",
				"License",
				"Console",
				"monitoring",
			},
		},
		{
			name:   "BasePath",
			banner: startupBanner{url: url + "/dagu", setupRequired: true},
			contains: []string{
				url + "/dagu/setup",
				"Web UI:  " + url + "/dagu\n",
			},
			notContains: []string{url + "/license"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			tt.banner.write(&out)
			for _, want := range tt.contains {
				require.Contains(t, out.String(), want)
			}
			for _, unwanted := range tt.notContains {
				require.NotContains(t, out.String(), unwanted)
			}
		})
	}
}

func TestStopLocalAgentSessionCleanupHonorsShutdownContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- stopLocalAgentSessionCleanup(ctx, func() {}, done, nil)
	}()

	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(100 * time.Millisecond):
		close(done)
		<-result
		t.Fatal("agent session cleanup did not honor the shutdown context")
	}
}
