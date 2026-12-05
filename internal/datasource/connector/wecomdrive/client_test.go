package wecomdrive

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/utils"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func allowTestHosts(t *testing.T, hosts string) {
	t.Helper()
	t.Setenv("SSRF_WHITELIST", hosts)
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
}

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestListingUsesDocumentedPaginationAndRefreshesExpiredToken(t *testing.T) {
	c := newClient(config{corpID: "corp", secret: "secret", spaceID: "space"})
	tokens, lists := 0, 0
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/cgi-bin/gettoken" {
			tokens++
			if r.URL.Query().Get("corpsecret") != "secret" {
				t.Fatal("missing secret")
			}
			return response(`{"errcode":0,"access_token":"token","expires_in":7200}`), nil
		}
		lists++
		var input map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if input["fatherid"] != "space" || input["spaceid"] != "space" {
			t.Fatalf("wrong root: %v", input)
		}
		if lists == 1 {
			return response(`{"errcode":42001}`), nil
		}
		if input["start"] == float64(0) {
			return response(`{"errcode":0,"has_more":true,"next_start":17,"file_list":{"item":[{
				"fileid":"a","spaceid":"space","fatherid":"space","file_name":"a.pdf","file_type":2,"file_status":1
			}]}}`), nil
		}
		if input["start"] != float64(17) {
			t.Fatalf("offset must come from next_start: %v", input)
		}
		return response(`{"errcode":0,"has_more":false,"file_list":{"item":[]}}`), nil
	})
	files, err := c.list(context.Background(), "space")
	if err != nil || len(files) != 1 || tokens != 2 || lists != 3 {
		t.Fatalf("files=%v err=%v tokens=%d lists=%d", files, err, tokens, lists)
	}
}

func TestListingRejectsNonAdvancingPagination(t *testing.T) {
	c := newClient(config{spaceID: "space"})
	c.token = "token"
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(`{"errcode":0,"has_more":true,"next_start":0,"file_list":{"item":[]}}`), nil
	})
	if _, err := c.list(context.Background(), "space"); err == nil {
		t.Fatal("accepted incomplete listing")
	}
}

func TestDownloadUsesCookieWithoutLeakingAPIToken(t *testing.T) {
	allowTestHosts(t, "file.work.weixin.qq.com")
	c := newClient(config{})
	c.token = "api-secret"
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(`{"errcode":0,"download_url":"https://file.work.weixin.qq.com/report",
			"cookie_name":"ticket","cookie_value":"signed-cookie"}`), nil
	})
	c.files.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("API credentials sent to download host")
		}
		cookie, err := r.Cookie("ticket")
		if err != nil || cookie.Value != "signed-cookie" {
			t.Fatal("missing download cookie")
		}
		return response("report"), nil
	})
	data, err := c.download(context.Background(), fileInfo{ID: "file", Size: 6})
	if err != nil || string(data) != "report" {
		t.Fatalf("data=%q err=%v", data, err)
	}
}

func TestAPIErrorDoesNotEchoCredentialsOrUpstreamMessage(t *testing.T) {
	c := newClient(config{secret: "secret"})
	c.token = "token"
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(`{"errcode":40013,"errmsg":"secret token signed-cookie"}`), nil
	})
	_, err := c.list(context.Background(), "space")
	if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "token") {
		t.Fatalf("unsafe error: %v", err)
	}
}

func TestListingRejectsMissingCompletionFlag(t *testing.T) {
	c := newClient(config{spaceID: "space"})
	c.token = "token"
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(`{"errcode":0,"file_list":{"item":[]}}`), nil
	})
	if _, err := c.list(context.Background(), "space"); err == nil {
		t.Fatal("missing completion flag accepted as a complete listing")
	}
}

func TestDownloadRedirectDropsCookieAndReferrer(t *testing.T) {
	allowTestHosts(t, "file.work.weixin.qq.com,cdn.work.weixin.qq.com")
	c := newClient(config{})
	c.token = "token"
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(`{"errcode":0,"download_url":"https://file.work.weixin.qq.com/file?signed=secret",
			"cookie_name":"ticket","cookie_value":"secret"}`), nil
	})
	c.files.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "file.work.weixin.qq.com" {
			res := response("")
			res.StatusCode = http.StatusFound
			res.Header.Set("Location", "https://cdn.work.weixin.qq.com/file")
			return res, nil
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
			t.Fatal("download credentials leaked to another origin")
		}
		return response("file"), nil
	})
	if _, err := c.download(context.Background(), fileInfo{ID: "f", Size: 4}); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadRejectsSizeMismatch(t *testing.T) {
	allowTestHosts(t, "file.work.weixin.qq.com")
	c := newClient(config{})
	c.token = "token"
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(`{"errcode":0,"download_url":"https://file.work.weixin.qq.com/file",
			"cookie_name":"ticket","cookie_value":"secret"}`), nil
	})
	c.files.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response("half"), nil
	})
	if _, err := c.download(context.Background(), fileInfo{ID: "f", Size: 8}); err == nil {
		t.Fatal("partial file accepted")
	}
}
