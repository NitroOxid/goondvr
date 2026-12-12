package bongacams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/HeapOfChaos/goondvr/internal"
	"github.com/HeapOfChaos/goondvr/server"
	"github.com/HeapOfChaos/goondvr/site"
)

type Bongacams struct{}

func New() *Bongacams { return &Bongacams{} }

func (b *Bongacams) FetchStream(ctx context.Context, req *internal.Req, username string) (*site.StreamInfo, error) {
	info, err := fetchStream(ctx, req, username)
	if err != nil {
		return info, err
	}
	if info == nil || info.HLSURL == "" {
		return nil, nil
	}
	return info, nil
}

func (b *Bongacams) FetchLastBroadcast(_ context.Context, _ *internal.Req, _ string) (int64, error) {
	return 0, nil
}

type amfResponse struct {
	LocalData struct {
		VideoServerUrl string `json:"videoServerUrl"`
	} `json:"localData"`
	PerformerData struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
	} `json:"performerData"`
}

func fetchStream(ctx context.Context, req *internal.Req, username string) (*site.StreamInfo, error) {
	baseURL := "https://bongacams.com"
	apiURL := baseURL + "/tools/amf.php"

	postData := url.Values{}
	postData.Set("method", "getRoomData")
	postData.Add("args[]", username)
	postData.Add("args[]", "false")

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, strings.NewReader(postData.Encode()))
	if err != nil {
		return nil, fmt.Errorf("bongacams: new request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	httpReq.Header.Set("Referer", baseURL+"/")
	httpReq.Header.Set("Origin", baseURL)
	httpReq.Header.Set("X-Requested-With", "XMLHttpRequest")
	httpReq.Header.Set("Accept", "application/json, text/javascript, */*; q=0.01")
	httpReq.Header.Set("Accept-Language", "en-US,en;q=0.9")

	ua := server.Config.UserAgent
	if ua == "" {
		ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	}
	httpReq.Header.Set("User-Agent", ua)

	if server.Config.Cookies != "" {
		httpReq.Header.Set("Cookie", internal.NormalizeCookieString(server.Config.Cookies))
	}

	bodyStr, err := req.DoRequest(httpReq)
	if err != nil {
		if errors.Is(err, internal.ErrCloudflareBlocked) {
			return nil, fmt.Errorf("bongacams: cloudflare blocked: %w", err)
		}
		return nil, fmt.Errorf("bongacams: request amf.php: %w", err)
	}

	var resp amfResponse
	if err := json.Unmarshal([]byte(bodyStr), &resp); err != nil {
		return parseLooseAMFResponse(username, bodyStr)
	}

	videoServerUrl := strings.TrimSpace(resp.LocalData.VideoServerUrl)
	if videoServerUrl == "" {
		return nil, internal.ErrChannelOffline
	}
	if strings.HasPrefix(videoServerUrl, "//") {
		videoServerUrl = "https:" + videoServerUrl
	} else if !strings.HasPrefix(videoServerUrl, "http") {
		videoServerUrl = "https://" + videoServerUrl
	}

	uploaderID := strings.TrimSpace(resp.PerformerData.Username)
	if uploaderID == "" {
		uploaderID = username
	}

	hlsURL := fmt.Sprintf("%s/hls/stream_%s/playlist.m3u8", strings.TrimRight(videoServerUrl, "/"), uploaderID)

	// Quick liveness check – if the master playlist is not reachable, treat as offline.
	if _, err := req.Get(ctx, hlsURL); err != nil {
		return nil, internal.ErrChannelOffline
	}

	return &site.StreamInfo{
		HLSURL:     hlsURL,
		RoomTitle:  strings.TrimSpace(resp.PerformerData.DisplayName),
		CDNReferer: "https://bongacams.com/",
	}, nil
}

func parseLooseAMFResponse(username, body string) (*site.StreamInfo, error) {
	videoServerUrl := extractJSONString(body, "videoServerUrl")
	if videoServerUrl == "" {
		return nil, fmt.Errorf("bongacams: unable to parse amf response")
	}
	if strings.HasPrefix(videoServerUrl, "//") {
		videoServerUrl = "https:" + videoServerUrl
	} else if !strings.HasPrefix(videoServerUrl, "http") {
		videoServerUrl = "https://" + videoServerUrl
	}

	displayName := extractJSONString(body, "displayName")
	uploaderID := extractJSONString(body, "username")
	if uploaderID == "" {
		uploaderID = username
	}

	hlsURL := fmt.Sprintf("%s/hls/stream_%s/playlist.m3u8", strings.TrimRight(videoServerUrl, "/"), uploaderID)
	return &site.StreamInfo{
		HLSURL:     hlsURL,
		RoomTitle:  displayName,
		CDNReferer: "https://bongacams.com/",
	}, nil
}

var jsonStringFieldPattern = regexp.MustCompile(`"([a-zA-Z0-9_]+)"\s*:\s*"((?:\\.|[^\"])*)"`)

func extractJSONString(body, field string) string {
	for _, m := range jsonStringFieldPattern.FindAllStringSubmatch(body, -1) {
		if len(m) != 3 || m[1] != field {
			continue
		}
		if v, err := strconv.Unquote(`"` + m[2] + `"`); err == nil {
			return v
		}
		return m[2]
	}
	return ""
}

var _ site.Site = (*Bongacams)(nil)

