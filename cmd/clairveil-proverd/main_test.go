package main

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"

	privacyproverservice "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/proverservice"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestCheckHealth(t *testing.T) {
	config := privacyproverservice.DefaultServerConfig()
	config.BearerToken = "healthcheck-test"
	var hits atomic.Int32
	server, err := config.HTTPServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != privacyproverservice.HealthPath {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
	}))
	require.NoError(t, err)
	local := httptest.NewServer(server.Handler)
	defer local.Close()
	addr := local.Listener.Addr().String()
	require.NoError(t, checkHealth(addr, config.BearerToken))
	require.ErrorContains(t, checkHealth(addr, ""), "401")
	require.ErrorContains(t, checkHealth(addr, "incorrect"), "401")

	t.Setenv(privacyproverservice.BearerTokenEnv, config.BearerToken)
	output, err := exec.Command(os.Args[0], "-healthcheck", "-listen", addr).CombinedOutput()
	require.NoError(t, err, "%s", output)
	require.EqualValues(t, 2, hits.Load())
}

func TestLocalHealthAddress(t *testing.T) {
	for listen, want := range map[string]string{
		privacyproverservice.DefaultListenAddress: "127.0.0.1:8080",
		"0.0.0.0:8080":   "127.0.0.1:8080",
		":8181":          "127.0.0.1:8181",
		"127.0.0.2:8181": "127.0.0.2:8181",
		"[::]:8181":      "[::1]:8181",
		"[::1]:8181":     "[::1]:8181",
	} {
		addr, err := localHealthAddress(listen)
		require.NoError(t, err)
		require.Equal(t, want, addr.String())
	}
	_, err := localHealthAddress("192.0.2.123:8181")
	require.ErrorContains(t, err, "local listen address")

	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)
	for _, local := range addrs {
		if ip, ok := local.(*net.IPNet); ok && ip.IP.IsGlobalUnicast() {
			listen := net.JoinHostPort(ip.IP.String(), "8181")
			addr, err := localHealthAddress(listen)
			require.NoError(t, err)
			require.Equal(t, listen, addr.String())
		}
	}
}

func TestCheckHealthUsesDirectConnectionAndRejectsRedirect(t *testing.T) {
	prior := http.DefaultTransport
	http.DefaultTransport = &http.Transport{Proxy: func(*http.Request) (*url.URL, error) {
		return nil, errors.New("unexpected proxy lookup")
	}}
	t.Cleanup(func() { http.DefaultTransport = prior })
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == privacyproverservice.HealthPath {
			http.Redirect(w, r, "/other", http.StatusFound)
		}
	}))
	defer local.Close()
	require.ErrorContains(t, checkHealth(local.Listener.Addr().String(), "healthcheck-test"), "302")
}

func TestConfigureSDKUsesClairveilAddressPrefix(t *testing.T) {
	configureSDK()

	if got := sdk.GetConfig().GetBech32AccountAddrPrefix(); got != "clair" {
		t.Fatalf("unexpected account address prefix %q", got)
	}
}
