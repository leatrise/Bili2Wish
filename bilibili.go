package main

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const biliPageSize = 30

var errBiliLogin = errors.New("B 站登录态已失效，请更新 BILI_COOKIE 后重启服务")

type video struct {
	BVID        string `json:"bvid"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Cover       string `json:"pic"`
	Author      string `json:"author"`
	Duration    string `json:"length"`
	PublishedAt int64  `json:"created"`
}

type bilibiliClient struct {
	http       *http.Client
	base       string
	pageDelay  time.Duration
	pageJitter time.Duration
	cookies    []*http.Cookie
}

func newBilibiliClient(cookieHeader string) (bilibiliClient, error) {
	b := bilibiliClient{
		http: &http.Client{
			Timeout: 20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		base:       "https://api.bilibili.com",
		pageDelay:  2 * time.Second,
		pageJitter: 500 * time.Millisecond,
	}
	if cookieHeader = strings.TrimSpace(cookieHeader); cookieHeader == "" {
		return b, nil
	}
	cookies, err := http.ParseCookie(cookieHeader)
	if err != nil || !slices.ContainsFunc(cookies, func(cookie *http.Cookie) bool {
		return cookie.Name == "SESSDATA" && cookie.Value != ""
	}) {
		return bilibiliClient{}, errors.New("BILI_COOKIE 必须是包含 SESSDATA 的 B 站 Cookie")
	}
	b.cookies = cookies
	return b, nil
}

func (b bilibiliClient) get(ctx context.Context, endpoint, referer string, data any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base+endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Bili2Wish/0.1")
	if referer != "" {
		req.Header.Set("Referer", referer)
		req.Header.Set("Origin", "https://space.bilibili.com")
	}
	for _, cookie := range b.cookies {
		req.AddCookie(cookie)
	}
	resp, err := b.http.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接 B 站: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 412 || resp.StatusCode == 429 {
		return fmt.Errorf("B 站限制了当前请求（HTTP %d），请稍后重试", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("B 站返回 HTTP %d", resp.StatusCode)
	}
	var result struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&result); err != nil {
		return fmt.Errorf("B 站未返回有效的 JSON: %w", err)
	}
	if result.Code == -101 && len(b.cookies) != 0 {
		return errBiliLogin
	}
	if result.Code != 0 && !(result.Code == -101 && endpoint == "/x/web-interface/nav") {
		return fmt.Errorf("B 站返回错误 %d：%s", result.Code, result.Message)
	}
	if err := json.Unmarshal(result.Data, data); err != nil {
		return fmt.Errorf("B 站响应格式有误: %w", err)
	}
	return nil
}

func (b bilibiliClient) signingKey(ctx context.Context) (string, error) {
	var nav struct {
		IsLogin bool `json:"isLogin"`
		WBI     struct {
			Image string `json:"img_url"`
			Sub   string `json:"sub_url"`
		} `json:"wbi_img"`
	}
	if err := b.get(ctx, "/x/web-interface/nav", "", &nav); err != nil {
		return "", err
	}
	if len(b.cookies) != 0 && !nav.IsLogin {
		return "", errBiliLogin
	}
	return wbiKey(nav.WBI.Image, nav.WBI.Sub)
}

func (b bilibiliClient) creatorName(ctx context.Context, uid string) (string, error) {
	var profile struct {
		Card struct {
			Name string `json:"name"`
		} `json:"card"`
	}
	if err := b.get(ctx, "/x/web-interface/card?mid="+uid, "https://space.bilibili.com/"+uid, &profile); err != nil {
		return "", err
	}
	name := strings.TrimSpace(profile.Card.Name)
	if name == "" {
		return "", errors.New("B 站未返回 UP 主昵称")
	}
	return name, nil
}

func (b bilibiliClient) videos(run *syncRun, uid string, existing map[string]struct{}, progress func(int, int)) ([]video, error) {
	type pageResult struct {
		List *struct {
			Videos []video `json:"vlist"`
		} `json:"list"`
		Page *struct {
			Count int `json:"count"`
		} `json:"page"`
	}
	newVideos := []video{}
	seen := map[string]bool{}
	var total int
	var key string
	var keyContext context.Context
	for page := 1; ; page++ {
		params := url.Values{
			"mid": {uid}, "pn": {strconv.Itoa(page)}, "ps": {strconv.Itoa(biliPageSize)}, "order": {"pubdate"},
			"tid": {"0"}, "keyword": {""}, "platform": {"web"},
			"web_location": {"333.1387"}, "order_avoided": {"true"},
		}
		var result pageResult
		referer := "https://space.bilibili.com/" + uid
		if err := run.step(func(ctx context.Context) error {
			if keyContext != ctx {
				var err error
				key, err = b.signingKey(ctx)
				if err != nil {
					return fmt.Errorf("获取 B 站投稿签名: %w", err)
				}
				keyContext = ctx
			}
			query := signWBI(params, key, time.Now().Unix())
			result = pageResult{}
			if err := b.get(ctx, "/x/space/wbi/arc/search?"+query, referer, &result); err != nil {
				return fmt.Errorf("第 %d 页：%w", page, err)
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if result.List == nil || result.Page == nil || result.Page.Count < 0 {
			return nil, fmt.Errorf("第 %d 页缺少有效投稿列表或总数", page)
		}
		if page == 1 {
			total = result.Page.Count
		}
		if total != result.Page.Count {
			return nil, fmt.Errorf("同步期间投稿总数有变化，请重新同步")
		}
		previouslyFetched := len(newVideos)
		for _, item := range result.List.Videos {
			if item.BVID == "" || seen[item.BVID] {
				return nil, fmt.Errorf("第 %d 页包含缺失或重复的 BV 号，请重新同步", page)
			}
			seen[item.BVID] = true
			if _, known := existing[item.BVID]; known {
				continue
			}
			if strings.HasPrefix(item.Cover, "//") {
				item.Cover = "https:" + item.Cover
			} else if strings.HasPrefix(item.Cover, "http://") {
				item.Cover = "https://" + strings.TrimPrefix(item.Cover, "http://")
			}
			newVideos = append(newVideos, item)
		}
		pageSize := len(result.List.Videos)
		if len(seen) > total || (pageSize == 0 && len(seen) < total) {
			return nil, fmt.Errorf("投稿列表不完整（收到 %d 条，上游报告 %d 条），请重新同步", len(seen), total)
		}
		progress(len(newVideos), max(total-len(existing), 0))
		if len(seen) == total || (pageSize > 0 && len(newVideos) == previouslyFetched) {
			return newVideos, nil
		}
		delay := b.pageDelay + rand.N(2*b.pageJitter+1) - b.pageJitter
		if err := run.step(func(ctx context.Context) error {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		}); err != nil {
			return nil, err
		}
	}
}

func wbiKey(image, sub string) (string, error) {
	imageFile, subFile := path.Base(image), path.Base(sub)
	key := strings.TrimSuffix(imageFile, path.Ext(imageFile)) + strings.TrimSuffix(subFile, path.Ext(subFile))
	if len(key) != 64 {
		return "", fmt.Errorf("B 站响应缺少 WBI 签名参数")
	}
	order := [...]int{46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35,
		27, 43, 5, 49, 33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13}
	var mixed [len(order)]byte
	for i, index := range order {
		mixed[i] = key[index]
	}
	return string(mixed[:]), nil
}

func signWBI(params url.Values, key string, timestamp int64) string {
	params.Set("wts", strconv.FormatInt(timestamp, 10))
	query := params.Encode()
	// WBI requires MD5 of the sorted, URL-encoded parameters plus the mixed key.
	signature := md5.Sum([]byte(query + key))
	return fmt.Sprintf("%s&w_rid=%x", query, signature)
}
