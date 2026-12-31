package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Tencent/WeKnora/internal/utils"
	ws "github.com/gorilla/websocket"
	larkcache "github.com/larksuite/oapi-sdk-go/v3/cache"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

const (
	feishuWSDefaultPingInterval      = 2 * time.Minute
	feishuWSDefaultReconnectInterval = 2 * time.Minute
	feishuWSDefaultReconnectNonce    = 30
	feishuWSBootstrapMaxBytes        = 1 << 20 // 1 MiB
	feishuWSMaxMessageBytes          = 8 << 20 // 8 MiB
	feishuWSMaxFragmentParts         = 64
)

// safeLarkWSClient implements the Feishu/Lark WebSocket long-connection protocol
// using SSRF-pinned HTTP bootstrap and WebSocket dialers instead of the SDK's
// unpinned http.DefaultClient + websocket.DefaultDialer.
type safeLarkWSClient struct {
	appID        string
	appSecret    string
	domain       string
	eventHandler *dispatcher.EventDispatcher
	logger       larkcore.Logger

	bootstrapClient *http.Client
	wsDialer        *ws.Dialer
	cache           *larkcache.Cache

	mu                sync.Mutex
	conn              *ws.Conn
	connURL           *url.URL
	connID            string
	serviceID         string
	autoReconnect     bool
	reconnectNonce    int
	reconnectCount    int
	reconnectInterval time.Duration
	pingInterval      time.Duration
	closed            atomic.Bool
	cancel            context.CancelFunc
}

func newSafeLarkWSClient(
	appID, appSecret, domain string,
	eventHandler *dispatcher.EventDispatcher,
	sdkLogger larkcore.Logger,
) *safeLarkWSClient {
	bootstrapClient := utils.NewSSRFSafeHTTPClient(utils.SSRFSafeHTTPClientConfig{
		Timeout:      15 * time.Second,
		MaxRedirects: 0, // never follow redirects when sending app_secret
	})
	wsDialer := &ws.Dialer{
		HandshakeTimeout: 15 * time.Second,
		Proxy:            nil,
		NetDialContext:   utils.SSRFSafeDialContext,
	}
	return &safeLarkWSClient{
		appID:             appID,
		appSecret:         appSecret,
		domain:            strings.TrimRight(strings.TrimSpace(domain), "/"),
		eventHandler:      eventHandler,
		logger:            sdkLogger,
		bootstrapClient:   bootstrapClient,
		wsDialer:          wsDialer,
		cache:             larkcache.New(30 * time.Second),
		autoReconnect:     true,
		reconnectNonce:    feishuWSDefaultReconnectNonce,
		reconnectCount:    -1,
		reconnectInterval: feishuWSDefaultReconnectInterval,
		pingInterval:      feishuWSDefaultPingInterval,
	}
}

// validateFeishuWSURL ensures the WebSocket endpoint returned by the bootstrap
// API uses ws(s):// and passes SSRF validation before dialing.
func validateFeishuWSURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("invalid feishu websocket URL: %w", err)
	}
	if u.Scheme != "wss" && u.Scheme != "ws" {
		return nil, fmt.Errorf("feishu websocket URL must use ws(s):// scheme, got %q", u.Scheme)
	}
	masked := *u
	masked.Scheme = "https"
	if err := utils.ValidateURLForSSRF(masked.String()); err != nil {
		return nil, fmt.Errorf("feishu websocket URL rejected by SSRF guard: %w", err)
	}
	return u, nil
}

func (c *safeLarkWSClient) Start(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()
	defer cancel()

	if err := c.connect(runCtx); err != nil {
		c.logger.Error(runCtx, c.fmtLog("connect failed, err: %v", err)...)
		if _, ok := err.(*larkws.ClientError); ok {
			return err
		}
		c.disconnect(runCtx)
		if !c.shouldReconnect(runCtx) {
			return err
		}
		if err := c.reconnect(runCtx); err != nil {
			return err
		}
	}

	go c.pingLoop(runCtx)
	<-runCtx.Done()
	c.disconnect(context.Background())
	return nil
}

func (c *safeLarkWSClient) Close() {
	c.closed.Store(true)
	c.mu.Lock()
	c.autoReconnect = false
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.disconnect(context.Background())
}

func (c *safeLarkWSClient) shouldReconnect(ctx context.Context) bool {
	c.mu.Lock()
	auto := c.autoReconnect
	c.mu.Unlock()
	return auto && !c.closed.Load() && ctx.Err() == nil
}

func (c *safeLarkWSClient) connect(ctx context.Context) error {
	c.mu.Lock()
	if c.conn != nil {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()

	connURL, err := c.getConnURL(ctx)
	if err != nil {
		c.logger.Warn(ctx, c.fmtLog("get conn url failed, err: %v", err)...)
		return err
	}

	u, err := validateFeishuWSURL(connURL)
	if err != nil {
		return err
	}

	conn, resp, err := c.wsDialer.DialContext(ctx, connURL, nil)
	if err != nil {
		if resp != nil {
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusSwitchingProtocols {
				return parseFeishuHandshakeErr(resp)
			}
		}
		return err
	}
	if resp != nil {
		_ = resp.Body.Close()
	}
	conn.SetReadLimit(feishuWSMaxMessageBytes)

	c.mu.Lock()
	if c.closed.Load() || ctx.Err() != nil {
		c.mu.Unlock()
		_ = conn.Close()
		return context.Canceled
	}
	c.conn = conn
	c.connURL = u
	c.connID = u.Query().Get(larkws.DeviceID)
	c.serviceID = u.Query().Get(larkws.ServiceID)
	c.mu.Unlock()

	c.logger.Info(ctx, c.fmtLog("connected to %s", u.Redacted())...)
	go c.receiveMessageLoop(ctx, conn)
	return nil
}

func (c *safeLarkWSClient) getConnURL(ctx context.Context) (string, error) {
	if c.appSecret == "" {
		return "", larkws.NewClientError(larkcore.ErrCodeAppSecretAndClientAssertionEmpty, "appSecret cannot be empty")
	}
	requestURL := c.domain + larkws.GenEndpointUri
	if err := utils.ValidateURLForSSRF(requestURL); err != nil {
		return "", fmt.Errorf("feishu bootstrap URL rejected by SSRF guard: %w", err)
	}

	bs, err := json.Marshal(&larkws.BootstrapRequest{
		AppID:     c.appID,
		AppSecret: c.appSecret,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL, bytes.NewReader(bs))
	if err != nil {
		return "", err
	}
	req.Header.Set("locale", "zh")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", larkcore.UserAgent(""))

	resp, err := c.bootstrapClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, feishuWSBootstrapMaxBytes))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		c.logger.Warn(ctx, fmt.Sprintf("response status code %d", resp.StatusCode))
		serverMsg := "system busy"
		var errResp struct {
			Msg string `json:"msg"`
		}
		if json.Unmarshal(respBody, &errResp) == nil && errResp.Msg != "" {
			serverMsg = errResp.Msg
		}
		return "", larkws.NewServerError(resp.StatusCode, serverMsg)
	}

	var endpointResp larkws.EndpointResp
	if err := json.Unmarshal(respBody, &endpointResp); err != nil {
		return "", err
	}
	switch endpointResp.Code {
	case larkws.OK:
	case larkws.SystemBusy:
		return "", larkws.NewServerError(endpointResp.Code, "system busy")
	case larkws.InternalError:
		return "", larkws.NewServerError(endpointResp.Code, endpointResp.Msg)
	default:
		return "", larkws.NewClientError(endpointResp.Code, endpointResp.Msg)
	}
	if endpointResp.Data == nil || endpointResp.Data.Url == "" {
		return "", larkws.NewServerError(http.StatusInternalServerError, "endpoint is null")
	}
	if endpointResp.Data.ClientConfig != nil {
		c.configure(endpointResp.Data.ClientConfig)
	}
	return endpointResp.Data.Url, nil
}

func (c *safeLarkWSClient) reconnect(ctx context.Context) error {
	c.mu.Lock()
	nonce := c.reconnectNonce
	maxCount := c.reconnectCount
	interval := c.reconnectInterval
	c.mu.Unlock()

	if nonce > 0 {
		//nolint:gosec // non-cryptographic reconnect jitter
		delay := time.Duration(rand.Intn(nonce*1000)) * time.Millisecond
		if !sleepWithContext(ctx, delay) {
			return ctx.Err()
		}
	}

	for i := 0; maxCount < 0 || i < maxCount; i++ {
		if !c.shouldReconnect(ctx) {
			return ctx.Err()
		}
		c.logger.Info(ctx, c.fmtLog("trying to reconnect: %d", i+1)...)
		err := c.connect(ctx)
		if err == nil {
			return nil
		}
		if _, ok := err.(*larkws.ClientError); ok {
			return err
		}
		c.logger.Error(ctx, c.fmtLog("connect failed, err: %v", err)...)
		if !sleepWithContext(ctx, interval) {
			return ctx.Err()
		}
	}
	return fmt.Errorf("unable to connect to server after %d retries", maxCount)
}

func (c *safeLarkWSClient) disconnect(ctx context.Context) {
	c.mu.Lock()
	conn := c.conn
	u := c.connURL
	c.conn = nil
	c.connURL = nil
	c.connID = ""
	c.serviceID = ""
	c.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
		if u != nil {
			c.logger.Info(ctx, c.fmtLog("disconnected from %s", u.Redacted())...)
		}
	}
}

func (c *safeLarkWSClient) pingLoop(ctx context.Context) {
	for {
		c.mu.Lock()
		interval := c.pingInterval
		conn := c.conn
		svcID := c.serviceID
		c.mu.Unlock()
		if interval <= 0 {
			interval = feishuWSDefaultPingInterval
		}
		if conn != nil {
			id, _ := strconv.ParseInt(svcID, 10, 32)
			frame := larkws.NewPingFrame(int32(id))
			if bs, err := frame.Marshal(); err == nil {
				if err := c.writeMessage(ws.BinaryMessage, bs); err != nil {
					c.logger.Warn(ctx, c.fmtLog("ping failed, err: %v", err)...)
				} else {
					c.logger.Debug(ctx, c.fmtLog("ping success")...)
				}
			}
		}
		if !sleepWithContext(ctx, interval) {
			return
		}
	}
}

func (c *safeLarkWSClient) receiveMessageLoop(ctx context.Context, conn *ws.Conn) {
	defer func() {
		c.disconnect(ctx)
		if c.shouldReconnect(ctx) {
			if err := c.reconnect(ctx); err != nil && ctx.Err() == nil {
				c.logger.Error(ctx, err)
			}
		}
	}()

	for {
		mt, msg, err := conn.ReadMessage()
		if err != nil {
			if !c.closed.Load() && ctx.Err() == nil {
				c.logger.Error(ctx, c.fmtLog("receive message failed, err: %v", err)...)
			}
			return
		}
		if mt != ws.BinaryMessage {
			c.logger.Warn(ctx, c.fmtLog("receive unknown message, message_type: %d", mt)...)
			continue
		}
		go c.handleMessage(ctx, msg)
	}
}

func (c *safeLarkWSClient) handleMessage(ctx context.Context, msg []byte) {
	var frame larkws.Frame
	if err := frame.Unmarshal(msg); err != nil {
		c.logger.Error(ctx, c.fmtLog("unmarshal message failed, error: %v", err)...)
		return
	}
	switch larkws.FrameType(frame.Method) {
	case larkws.FrameTypeControl:
		c.handleControlFrame(ctx, frame)
	case larkws.FrameTypeData:
		c.handleDataFrame(ctx, frame)
	}
}

func (c *safeLarkWSClient) handleControlFrame(ctx context.Context, frame larkws.Frame) {
	hs := larkws.Headers(frame.Headers)
	if larkws.MessageType(hs.GetString(larkws.HeaderType)) != larkws.MessageTypePong {
		return
	}
	if len(frame.Payload) == 0 {
		return
	}
	var conf larkws.ClientConfig
	if err := json.Unmarshal(frame.Payload, &conf); err != nil {
		c.logger.Warn(ctx, c.fmtLog("unmarshal client config failed, err: %v", err)...)
		return
	}
	c.configure(&conf)
}

func (c *safeLarkWSClient) handleDataFrame(ctx context.Context, frame larkws.Frame) {
	hs := larkws.Headers(frame.Headers)
	sum := hs.GetInt(larkws.HeaderSum)
	seq := hs.GetInt(larkws.HeaderSeq)
	msgID := hs.GetString(larkws.HeaderMessageID)
	traceID := hs.GetString(larkws.HeaderTraceID)
	msgType := hs.GetString(larkws.HeaderType)

	pl := frame.Payload
	if sum > 1 {
		pl = c.combine(msgID, sum, seq, pl)
		if pl == nil {
			return
		}
	}

	if larkws.MessageType(msgType) != larkws.MessageTypeEvent || c.eventHandler == nil {
		return
	}

	start := time.Now().UnixMilli()
	rsp, err := c.eventHandler.Do(ctx, pl)
	hs.Add(larkws.HeaderBizRt, strconv.FormatInt(time.Now().UnixMilli()-start, 10))

	resp := larkws.NewResponseByCode(http.StatusOK)
	if err != nil {
		c.logger.Error(ctx, c.fmtLog("handle message failed, message_type: %s, message_id: %s, trace_id: %s, err: %v",
			msgType, msgID, traceID, err)...)
		resp = larkws.NewResponseByCode(http.StatusInternalServerError)
	} else if rsp != nil {
		resp.Data, err = json.Marshal(rsp)
		if err != nil {
			resp = larkws.NewResponseByCode(http.StatusInternalServerError)
		}
	}

	p, _ := json.Marshal(resp)
	frame.Payload = p
	frame.Headers = hs
	bs, err := frame.Marshal()
	if err != nil {
		return
	}
	if err := c.writeMessage(ws.BinaryMessage, bs); err != nil {
		c.logger.Error(ctx, c.fmtLog("response message failed, type: %s, message_id: %s, err: %v",
			msgType, msgID, err)...)
	}
}

func (c *safeLarkWSClient) combine(msgID string, sum, seq int, bs []byte) []byte {
	if sum <= 0 || sum > feishuWSMaxFragmentParts || seq < 0 || seq >= sum {
		return nil
	}
	val := c.cache.Get(msgID)
	var buf [][]byte
	if val == nil {
		buf = make([][]byte, sum)
	} else {
		buf = val.([][]byte)
		if len(buf) != sum {
			return nil
		}
	}
	buf[seq] = bs
	capacity := 0
	for _, v := range buf {
		if len(v) == 0 {
			c.cache.Set(msgID, buf, 5*time.Second)
			return nil
		}
		capacity += len(v)
	}
	pl := make([]byte, 0, capacity)
	for _, v := range buf {
		pl = append(pl, v...)
	}
	return pl
}

func (c *safeLarkWSClient) writeMessage(messageType int, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return fmt.Errorf("connection is closed")
	}
	return c.conn.WriteMessage(messageType, data)
}

func (c *safeLarkWSClient) configure(conf *larkws.ClientConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reconnectCount = conf.ReconnectCount
	if conf.ReconnectInterval > 0 {
		c.reconnectInterval = time.Duration(conf.ReconnectInterval) * time.Second
	}
	if conf.ReconnectNonce >= 0 {
		c.reconnectNonce = conf.ReconnectNonce
	}
	if conf.PingInterval > 0 {
		c.pingInterval = time.Duration(conf.PingInterval) * time.Second
	}
}

func (c *safeLarkWSClient) fmtLog(format string, args ...interface{}) []interface{} {
	c.mu.Lock()
	connID := c.connID
	c.mu.Unlock()
	out := []interface{}{fmt.Sprintf(format, args...)}
	if connID != "" {
		out = append(out, fmt.Sprintf("[conn_id=%s]", connID))
	}
	return out
}

func parseFeishuHandshakeErr(resp *http.Response) error {
	code, _ := strconv.Atoi(resp.Header.Get(larkws.HeaderHandshakeStatus))
	msg := resp.Header.Get(larkws.HeaderHandshakeMsg)
	switch code {
	case larkws.AuthFailed:
		authCode, _ := strconv.Atoi(resp.Header.Get(larkws.HeaderHandshakeAuthErrCode))
		if authCode == larkws.ExceedConnLimit {
			return larkws.NewClientError(code, msg)
		}
		return larkws.NewServerError(code, msg)
	case larkws.Forbidden:
		return larkws.NewClientError(code, msg)
	default:
		return larkws.NewServerError(code, msg)
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
