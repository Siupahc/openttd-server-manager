package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"openttd-server-manager/internal/openttd/versions"
	"openttd-server-manager/internal/server"
)

func (f *fakeServers) ListOpenTTDVersions(_ context.Context, forceRefresh bool) (server.VersionCatalog, error) {
	return server.VersionCatalog{}, f.record("versions %v", forceRefresh)
}

func (f *fakeServers) InstallOpenTTDVersion(_ context.Context, version string) (versions.InstalledVersion, error) {
	return versions.InstalledVersion{Version: version, BinaryPath: "/secret/openttd"}, f.record("install %s", version)
}

func (f *fakeServers) DeleteOpenTTDVersion(_ context.Context, version string, force bool) error {
	return f.record("delete-version %s %v", version, force)
}

func TestVersionRoutesRequireAuthAndMethods(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	expectRoutesRequireAuth(t, env, client, []route{
		{http.MethodGet, "/api/v1/versions"},
		{http.MethodPost, "/api/v1/versions/install"},
		{http.MethodDelete, "/api/v1/versions/15.3"},
	})
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		resp, body := send(t, client, method, env.url+"/api/v1/versions/install", "")
		expectError(t, resp, body, http.StatusMethodNotAllowed, CodeMethodNotAllowed)
		if got := resp.Header.Get("Allow"); got != "POST" {
			t.Errorf("%s install: Allow = %q", method, got)
		}
	}
	if calls := env.servers.recorded(); len(calls) != 0 {
		t.Errorf("calls = %q", calls)
	}
}

func TestVersionRoutes(t *testing.T) {
	t.Parallel()
	env := newTestEnv(t, testOptions{})
	client := env.login(t)
	call := routeCaller(t, env, client)
	body := call(http.MethodGet, "/api/v1/versions", "", 200, "versions false")
	for _, want := range []string{`"installed":[]`, `"available":[]`, `"usedBy":{}`} {
		if !strings.Contains(body, want) {
			t.Errorf("catalog %s lacks %s", body, want)
		}
	}
	call(http.MethodGet, "/api/v1/versions?refresh=true", "", 200, "versions true")
	body = call(http.MethodPost, "/api/v1/versions/install", `{"version":"15.3"}`, 201, "install 15.3")
	if !strings.Contains(body, `"version":"15.3"`) || strings.Contains(body, "secret") {
		t.Errorf("install = %s", body)
	}
	call(http.MethodPost, "/api/v1/versions/install", `{}`, 400)
	call(http.MethodDelete, "/api/v1/versions/15.3", "", 204, "delete-version 15.3 false")
	call(http.MethodDelete, "/api/v1/versions/15.3?force=true", "", 204, "delete-version 15.3 true")

	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("%w: %w", server.ErrInvalidInput, versions.ErrUnsupportedPlatform), 400, CodeInvalidInput},
		{fmt.Errorf("%w: %w", server.ErrConflict, versions.ErrAlreadyInstalling), 409, CodeConflict},
		{fmt.Errorf("install: %w", versions.ErrChecksumMismatch), 502, CodeUpstream},
		{fmt.Errorf("%w: %w", server.ErrUpstream, versions.ErrRateLimited), 502, CodeUpstream},
		{fmt.Errorf("install: %w", versions.ErrRateLimited), 502, CodeUpstream},
		{fmt.Errorf("%w: fetch failed", server.ErrUpstream), 502, CodeUpstream},
		{fmt.Errorf("%w: %w", server.ErrNotFound, versions.ErrNotFound), 404, CodeNotFound},
		{&url.Error{Op: "Get", URL: "http://x", Err: io.ErrUnexpectedEOF}, 502, CodeUpstream},
		{errors.New("disk on fire"), 500, CodeInternal},
	} {
		env.servers.reset(tc.err)
		resp, body := send(t, client, http.MethodPost, env.url+"/api/v1/versions/install", `{"version":"15.3"}`)
		expectError(t, resp, body, tc.status, tc.code)
	}
}

func TestUpstreamErrorMessages(t *testing.T) {
	t.Parallel()
	const limited = "GitHub API rate limit exceeded; try again later or set GITHUB_TOKEN"
	rateLimited := errors.New(limited)
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"rate limit":   {fmt.Errorf("%w: install: %w: %w", server.ErrUpstream, versions.ErrRateLimited, rateLimited), limited},
		"bare":         {fmt.Errorf("fetch: %w: %w", versions.ErrRateLimited, rateLimited), limited},
		"upstream":     {fmt.Errorf("%w: the service said no", server.ErrUpstream), "the service said no"},
		"unreachable":  {&url.Error{Op: "Get", URL: "http://x", Err: io.ErrUnexpectedEOF}, ""},
		"not upstream": {errors.New("disk on fire"), ""},
	} {
		status, code, message := DescribeServerError(tc.err)
		if tc.want == "" {
			if code == CodeUpstream && name == "not upstream" {
				t.Errorf("%s: code = %s", name, code)
			}
			continue
		}
		if status != http.StatusBadGateway || code != CodeUpstream || !strings.Contains(message, tc.want) ||
			strings.HasPrefix(message, server.ErrUpstream.Error()) {
			t.Errorf("%s: %d %s %q", name, status, code, message)
		}
	}
}
