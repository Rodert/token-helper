// Update check against GitHub Releases; no silent self-update.
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// 更新检查：查 GitHub Releases 最新版与当前版本比较，只提示并打开
// 下载页，不做静默自更新（签名/公证需维护者证书，见 visions.md）。

var releasesAPIURL = "https://api.github.com/repos/Rodert/token-helper/releases/latest"

// UpdateInfo 是更新检查结果。
type UpdateInfo struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	HasUpdate bool   `json:"hasUpdate"`
	URL       string `json:"url"` // 下载页
	Message   string `json:"message"`
}

// CheckUpdate 查询最新 Release。无 Release 时返回可读提示而非报错。
func CheckUpdate(ctx context.Context) *UpdateInfo {
	info := &UpdateInfo{Current: Version, URL: "https://github.com/Rodert/token-helper/releases"}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesAPIURL, nil)
	if err != nil {
		info.Message = "更新检查失败"
		return info
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := httpClient.Do(req)
	if err != nil {
		info.Message = "更新检查失败: " + friendlyNetError(err)
		return info
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		info.Message = "尚未发布正式版本"
		return info
	}
	if resp.StatusCode != http.StatusOK {
		info.Message = fmt.Sprintf("更新检查失败（HTTP %d）", resp.StatusCode)
		return info
	}
	var parsed struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&parsed); err != nil {
		info.Message = "更新信息格式无法识别"
		return info
	}
	info.Latest = strings.TrimPrefix(parsed.TagName, "v")
	if parsed.HTMLURL != "" {
		info.URL = parsed.HTMLURL
	}
	info.HasUpdate = CompareVersion(info.Latest, Version) > 0
	if info.HasUpdate {
		info.Message = fmt.Sprintf("有新版本 v%s（当前 v%s），点击打开下载页", info.Latest, Version)
	} else {
		info.Message = "已是最新版本 v" + Version
	}
	return info
}

// CompareVersion 比较语义版本（忽略 v 前缀与预发布后缀），返回 -1/0/1。
func CompareVersion(a, b string) int {
	pa, pb := parseVersion(a), parseVersion(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func parseVersion(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	var out [3]int
	for i, part := range strings.Split(v, ".") {
		if i >= 3 {
			break
		}
		out[i], _ = strconv.Atoi(part)
	}
	return out
}
