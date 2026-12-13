package availabilityprobe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

func probeTLS(c Config, hostname string) (*tls.Config, error) {
	tc := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: hostname, InsecureSkipVerify: !c.VerifyTLS}
	if c.AuthMethod == "x509" {
		pair, e := tls.X509KeyPair([]byte(c.PrivateKey), []byte(c.PrivateKey))
		if e != nil {
			return nil, e
		}
		tc.Certificates = []tls.Certificate{pair}
		if c.Password != "" {
			roots, e := x509.SystemCertPool()
			if e != nil {
				roots = x509.NewCertPool()
			}
			if !roots.AppendCertsFromPEM([]byte(c.Password)) {
				return nil, errors.New("invalid CA")
			}
			tc.RootCAs = roots
		}
	}
	return tc, nil
}
func probeTransport(ctx context.Context, c Config) (*http.Transport, error) {
	tc, e := probeTLS(c, "")
	if e != nil {
		return nil, e
	}
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: time.Duration(c.Timeout) * time.Second}).DialContext, TLSClientConfig: tc, TLSHandshakeTimeout: time.Duration(c.Timeout) * time.Second, DisableKeepAlives: true, ResponseHeaderTimeout: time.Duration(c.Timeout) * time.Second, MaxResponseHeaderBytes: 1 << 20}
	if c.DialContext != nil {
		if c.Options.ProxyURL != "" {
			return nil, errors.New("scoped probes do not use forward proxies")
		}
		tr.Proxy = nil
		tr.DialContext = c.DialContext
	}
	if c.Options.ProxyURL != "" {
		u, e := url.Parse(c.Options.ProxyURL)
		if e != nil {
			return nil, e
		}
		if c.ProxyUsername != "" {
			u.User = url.UserPassword(c.ProxyUsername, c.ProxyPassword)
		}
		if strings.HasPrefix(u.Scheme, "socks5") {
			var a *proxy.Auth
			if c.ProxyUsername != "" {
				a = &proxy.Auth{User: c.ProxyUsername, Password: c.ProxyPassword}
			}
			dialer, e := proxy.SOCKS5("tcp", u.Host, a, &net.Dialer{Timeout: time.Duration(c.Timeout) * time.Second})
			if e != nil {
				return nil, e
			}
			cd, ok := dialer.(proxy.ContextDialer)
			if !ok {
				return nil, errors.New("proxy does not support deadlines")
			}
			tr.Proxy = nil
			tr.DialContext = cd.DialContext
		} else {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	return tr, nil
}
func applyHTTPAuth(ctx context.Context, req *http.Request, c Config, tr *http.Transport) error {
	if c.AuthMethod != "oauth2" {
		return nil
	}
	values := url.Values{"grant_type": {"client_credentials"}}
	if c.Options.OAuthScope != "" {
		values.Set("scope", c.Options.OAuthScope)
	}
	if c.Options.OAuthAudience != "" {
		values.Set("audience", c.Options.OAuthAudience)
	}
	tokenReq, e := http.NewRequestWithContext(ctx, http.MethodPost, c.Options.OAuthURL, strings.NewReader(values.Encode()))
	if e != nil {
		return e
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenReq.SetBasicAuth(c.Username, c.Password)
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := client.Do(tokenReq)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New("token request failed")
	}
	body, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if e != nil || len(body) > 65536 {
		return errors.New("invalid token response")
	}
	var out struct {
		Token string `json:"access_token"`
		Type  string `json:"token_type"`
	}
	if json.Unmarshal(body, &out) != nil || out.Token == "" || strings.ContainsAny(out.Token, "\r\n") {
		return errors.New("invalid token response")
	}
	if out.Type != "" && !strings.EqualFold(out.Type, "Bearer") {
		return errors.New("unsupported token type")
	}
	req.Header.Set("Authorization", "Bearer "+out.Token)
	return nil
}
func rabbitNodesProbe(ctx context.Context, c Config) Result {
	nodes := append([]string{c.Target}, c.Options.RabbitNodes...)
	for i, node := range nodes {
		if ctx.Err() != nil {
			break
		}
		one := c
		one.Target = node
		one.Options.RabbitNodes = nil
		nodeCtx := ctx
		cancel := func() {}
		if end, ok := ctx.Deadline(); ok {
			nodeCtx, cancel = context.WithTimeout(ctx, time.Until(end)/time.Duration(len(nodes)-i))
		}
		r := httpProbe(nodeCtx, one)
		cancel()
		if r.Status == "normal" {
			return r
		}
		if r.Status == "unknown" {
			return r
		}
	}
	return Result{Status: "abnormal", Message: "RabbitMQ 所有配置节点均未通过检查"}
}

func (c Config) dialTLS(ctx context.Context, network, address string, config *tls.Config) (net.Conn, error) {
	conn, err := c.dialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	secure := tls.Client(conn, config)
	if err := secure.HandshakeContext(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return secure, nil
}
