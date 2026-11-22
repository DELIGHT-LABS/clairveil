package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	privacyproverservice "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/proverservice"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
)

func TestCheckHealth(t *testing.T) {
	config := privacyproverservice.DefaultServerConfig()
	config.BearerToken = "healthcheck-test"
	server, err := config.HTTPServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != privacyproverservice.HealthPath {
			http.NotFound(w, r)
		}
	}))
	require.NoError(t, err)
	local := httptest.NewServer(server.Handler)
	defer local.Close()
	addr := local.Listener.Addr().String()
	require.NoError(t, checkHealth(addr, config.BearerToken))
	require.ErrorContains(t, checkHealth(addr, ""), "401")
	require.ErrorContains(t, checkHealth(addr, "incorrect"), "401")
}

func TestConfigureSDKUsesClairveilAddressPrefix(t *testing.T) {
	configureSDK()

	if got := sdk.GetConfig().GetBech32AccountAddrPrefix(); got != "clair" {
		t.Fatalf("unexpected account address prefix %q", got)
	}
}
