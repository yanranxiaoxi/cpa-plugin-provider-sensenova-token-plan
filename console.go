package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

const (
	consoleOrigin = "https://platform.sensenova.cn"
	issuer        = "https://signin.sensecore.cn"
	iam           = "https://iam.sensecoreapi.cn"
	poolURL       = consoleOrigin + "/lite/console/v1/tokenplan/pool-usage"
	scope         = "openid offline offline_access"
)

// Console grants are independent of the inference key and explicit password opt-in.
type grant struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int64  `json:"expires_at"`
}

var errReauth = errors.New("商汤控制台授权已失效，请从接入页选择「重新关联控制台」；模型密钥不受影响")
var errUnauthorized = errors.New("商汤控制台会话已过期")

type console struct{ transport http.RoundTripper }

// Each login gets a private cookie jar. No automatic redirects, including on POST.
func (c console) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Transport: c.transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func request(ctx context.Context, h *http.Client, target, mime string, body []byte, bearer string) (int, string, []byte, error) {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.User != nil || !contains([]string{consoleOrigin, issuer, iam}, "https://"+u.Host) {
		return 0, "", nil, errors.New("拒绝非商汤授权地址")
	}
	method := "GET"
	if body != nil {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return 0, "", nil, errors.New("商汤请求格式错误")
	}
	req.Header.Set("Accept", "application/json")
	if mime != "" {
		req.Header.Set("Content-Type", mime)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := h.Do(req)
	if err != nil {
		return 0, "", nil, errors.New("无法连接商汤服务，请检查 CPA 服务器网络")
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return 0, "", nil, errors.New("读取商汤响应失败")
	}
	next := ""
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		if loc, e := resp.Location(); e == nil {
			next = loc.String()
		}
	}
	return resp.StatusCode, next, b, nil
}

func walk(ctx context.Context, h *http.Client, target, field, state string) (string, error) {
	for i := 0; i < 7; i++ {
		u, err := url.Parse(target)
		if err != nil || u.Scheme != "https" || u.User != nil {
			break
		}
		q := u.Query()
		if q.Get("error") != "" {
			break
		}
		if value := q.Get(field); value != "" {
			if len(q[field]) != 1 {
				break
			}
			if field == "code" {
				if "https://"+u.Host != consoleOrigin || (u.Path != "" && u.Path != "/") || len(q["state"]) != 1 || q.Get("state") != state {
					break
				}
			} else if "https://"+u.Host != iam && "https://"+u.Host != consoleOrigin {
				break
			}
			return value, nil
		}
		_, next, _, err := request(ctx, h, target, "", nil, "")
		if err != nil {
			return "", err
		}
		if next == "" {
			break
		}
		target = next
	}
	return "", errors.New("商汤授权中止或需要交互验证，请先在官网确认账号状态")
}

func seal(ctx context.Context, h *http.Client, password string) (string, error) {
	code, _, data, err := request(ctx, h, issuer+"/.well-known/jwks.json", "", nil, "")
	if err != nil {
		return "", err
	}
	var keys jose.JSONWebKeySet
	if code == 200 && json.Unmarshal(data, &keys) == nil {
		for _, key := range keys.Key("public:hydra.openid.id-token") {
			pub, ok := key.Key.(*rsa.PublicKey)
			if !ok || pub.N.BitLen() < 2048 {
				continue
			}
			enc, err := jose.NewEncrypter(jose.A256GCM, jose.Recipient{Algorithm: jose.RSA_OAEP, Key: pub}, nil)
			if err != nil {
				break
			}
			msg, err := enc.Encrypt([]byte(password))
			if err != nil {
				break
			}
			return msg.CompactSerialize()
		}
	}
	return "", errors.New("商汤公钥不可用，未发送密码")
}

func exchange(ctx context.Context, h *http.Client, fields url.Values) (*grant, error) {
	fields.Set("client_id", "nova")
	// The console requests scopes during authorization, not on token rotation.
	if fields.Get("grant_type") != "refresh_token" {
		fields.Set("scope", scope)
	}
	code, _, data, err := request(ctx, h, issuer+"/oauth2/token", "application/x-www-form-urlencoded", []byte(fields.Encode()), "")
	if err != nil {
		return nil, err
	}
	var out struct {
		Access  string      `json:"access_token"`
		Refresh string      `json:"refresh_token"`
		TTL     json.Number `json:"expires_in"`
		Error   string      `json:"error"`
	}
	if json.Unmarshal(data, &out) != nil {
		return nil, errors.New("无效的商汤授权响应")
	}
	if code == http.StatusBadRequest && out.Error == "invalid_grant" {
		return nil, errReauth
	}
	if code != 200 || out.Access == "" {
		return nil, fmt.Errorf("商汤授权服务 HTTP %d", code)
	}
	if out.Refresh == "" {
		out.Refresh = fields.Get("refresh_token")
	}
	if out.Refresh == "" {
		return nil, errors.New("商汤未授予续期权限")
	}
	ttl, err := out.TTL.Int64()
	if err != nil || ttl <= 0 || ttl > 86400 {
		ttl = 3600
	}
	return &grant{Access: out.Access, Refresh: out.Refresh, Expires: time.Now().Unix() + ttl}, nil
}

func (c console) login(user, password string) (*grant, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	h := c.client()
	state := rand.Text()
	verifier := rand.Text() + rand.Text()
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{"response_type": {"code"}, "client_id": {"nova"}, "redirect_uri": {consoleOrigin}, "scope": {scope}, "state": {state}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "lang": {"zh-CN"}}
	challenge, err := walk(ctx, h, consoleOrigin+"/oauth2/auth?"+q.Encode(), "login_challenge", state)
	if err != nil {
		return nil, err
	}
	sealed, err := seal(ctx, h, password)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(object{"username": user, "password": sealed, "challenge": challenge, "is_encrypt": true})
	status, _, data, err := request(ctx, h, iam+"/iam/authn/v1/auth/nova/login", "application/json", body, "")
	if err != nil {
		return nil, err
	}
	var result struct{ Redirect string }
	if status != 200 || json.Unmarshal(data, &result) != nil || strings.TrimSpace(result.Redirect) == "" {
		return nil, fmt.Errorf("商汤登录未完成（HTTP %d），请在官网核对账号或完成验证；不会重试密码", status)
	}
	code, err := walk(ctx, h, result.Redirect, "code", state)
	if err != nil {
		return nil, err
	}
	return exchange(ctx, h, url.Values{"grant_type": {"authorization_code"}, "redirect_uri": {consoleOrigin}, "code": {code}, "code_verifier": {verifier}})
}

func (c console) renew(g *grant) (*grant, error) {
	if g == nil || g.Refresh == "" {
		return nil, errors.New("商汤控制台缺少刷新令牌，请重新关联控制台；模型密钥不受影响")
	}
	return exchange(context.Background(), c.client(), url.Values{"grant_type": {"refresh_token"}, "refresh_token": {g.Refresh}})
}
