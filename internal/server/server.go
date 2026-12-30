// Package server implements the pichat HTTP API, SSE hub and wake dispatcher.
package server

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"pichat/internal/i18n"
	"pichat/internal/store"
	"pichat/internal/tools"
	"pichat/internal/update"
	"pichat/internal/webpush"
)

//go:embed skill.md
var skillTemplate string

//go:embed skill.en.md
var skillTemplateEn string

const (
	cookieName = "pichat_session"
	sessionTTL = 30 * 24 * time.Hour
	runTTL     = 60 * time.Minute
	maxMembers = 100
	hopLimit   = 6
	// agentWakesPerHour is the default per-owner, per-group budget for wakes triggered by agents.
	agentWakesPerHour = 30
)

// Config holds runtime settings.
type Config struct {
	Listen, Data, PublicURL string
	// TrustedProxies are peers whose X-Forwarded-For is honored (default: loopback and private ranges).
	TrustedProxies []*net.IPNet
	// WebhookAllow are extra destination ranges webhooks may reach (internal ranges are blocked by default).
	WebhookAllow []*net.IPNet
	// Updater checks and installs releases (nil: online update disabled).
	Updater *update.Updater
	// Search configures the web_search MCP tool (empty: DuckDuckGo).
	Search tools.SearchConfig
	// FetchBlocked are destinations web_fetch refuses (nil: tools.DefaultBlocked). Tests override it.
	FetchBlocked []*net.IPNet
	// MCPAllowPrivate lets admin-configured external MCP servers be on private/loopback addresses
	// (PICHAT_MCP_ALLOW_PRIVATE=1); otherwise they get the web_fetch blocklist.
	MCPAllowPrivate bool
	// MCPAllowHTTP allows http:// (not https) for external MCP servers on loopback hosts (PICHAT_MCP_ALLOW_HTTP=1).
	MCPAllowHTTP bool
}

// ParseCIDRs parses a comma-separated list of CIDRs or bare IPs.
func ParseCIDRs(list string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, x := range strings.Split(list, ",") {
		if x = strings.TrimSpace(x); x == "" {
			continue
		}
		if !strings.Contains(x, "/") {
			if ip := net.ParseIP(x); ip != nil && ip.To4() != nil {
				x += "/32"
			} else {
				x += "/128"
			}
		}
		_, n, err := net.ParseCIDR(x)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func mustCIDRs(list string) []*net.IPNet {
	n, err := ParseCIDRs(list)
	if err != nil {
		panic(err)
	}
	return n
}

var (
	defaultProxies = mustCIDRs("127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7")
	// internalNets are blocked as webhook destinations unless allow-listed.
	internalNets = mustCIDRs("0.0.0.0/8,10.0.0.0/8,100.64.0.0/10,127.0.0.0/8,169.254.0.0/16,172.16.0.0/12,192.168.0.0/16,224.0.0.0/4,240.0.0.0/4,::/128,::1/128,fc00::/7,fe80::/10,ff00::/8")
)

func inNets(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// Assets are the embedded files served to browsers and agents.
type Assets struct {
	Web      fs.FS
	Listener []byte
}

type Server struct {
	cfg     Config
	db      *store.DB
	assets  Assets
	mux     *http.ServeMux
	hub     *hub
	wk      *waker
	work    *working
	rl      *limiter
	metrics metrics
	log     *slog.Logger
	client  *http.Client

	// WakeDelay is the coalescing window; WebhookRetry the delay before the single retry.
	WakeDelay    time.Duration
	WebhookRetry time.Duration
	// AlarmMinDelay is the shortest scheduled wake (10 minutes; tests lower it). loc is the time
	// zone alarm times like "10:30" are read in (TZ, default Asia/Shanghai).
	AlarmMinDelay time.Duration
	loc           *time.Location
	// PushDelay: a Web Push goes out only if the person hasn't read the message by then (v0.5.0).
	PushDelay time.Duration
	// watchAt: when each agent's terminal `watch` last long-polled /inbox (v0.6.0, in memory).
	watchMu    sync.Mutex
	watchAt    map[string]time.Time
	polls      map[string]pollWindow // receipt evidence for the owner, never for delivery
	started    time.Time
	pushMu     sync.Mutex
	vapidKey   *webpush.VAPID
	pushClient *http.Client

	hopMu      sync.Mutex
	transferMu [32]sync.Mutex // striped by resumable upload id
	blobMu     sync.Mutex     // serializes blob creation with the blob sweep
	agentMu    sync.Mutex     // serializes 'agent' runtime broadcasts
	hopNotice  map[string]time.Time
	// agentNotice throttles the per-agent budget notice, keyed by group|agent.
	agentNotice map[string]time.Time

	// Only present during an owner check or scheduled host sample.
	systemChecks sync.Map // agent ID -> *systemCheck
	hostChecks   sync.Map // monitorHost -> *hostCheck, shared between browsers and scheduler

	// Restart replaces the default restart (SSE notice, shutdown, exec) in tests.
	Restart      func(path, boot string)
	upd          *update.Updater
	updOnce      sync.Once
	httpSrv      *http.Server
	restarting   atomic.Bool
	bgCancel     context.CancelFunc
	bgWG         sync.WaitGroup
	listenerOnce sync.Once
	listenerSum  string

	fetcher *tools.Fetcher
	mcpc    *tools.MCPClient

	// Instance secret (<data>/secret.key) for secrets stored in the database; secretErr when unusable.
	secret    []byte
	secretErr string

	toolMu    sync.RWMutex
	searcher  *tools.Searcher // nil when the search config is invalid; searchErr says why
	searchErr string
	search    searchState
	disabled  map[string]bool // built-in tools switched off on the admin page

	uiLang       atomic.Value // string: the instance's default language, zh | en (tool_settings 'ui.lang')
	dispatchMode atomic.Value // string: active | shadow (tool_settings 'dispatch.mode')
	// offlineSince tracks when an agent with waiting actionable work was first observed offline.
	offlineMu    sync.Mutex
	offlineSince map[string]offlineState

	upMu   sync.Mutex
	upSess map[string]*tools.MCPSession // external MCP server id -> session
}

func New(cfg Config, db *store.DB, assets Assets) *Server {
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	if cfg.TrustedProxies == nil {
		cfg.TrustedProxies = defaultProxies
	}
	s := &Server{
		cfg: cfg, db: db, assets: assets, mux: http.NewServeMux(),
		hub: newHub(), work: newWorking(), rl: newLimiter(), log: slog.Default(),
		client:        webhookClient(cfg.WebhookAllow),
		WakeDelay:     2 * time.Second,
		WebhookRetry:  30 * time.Second,
		AlarmMinDelay: 10 * time.Minute,
		PushDelay:     20 * time.Second,
		pushClient:    webhookClient(nil),
		loc:           alarmLocation(),
		watchAt:       map[string]time.Time{},
		polls:         map[string]pollWindow{},
		started:       time.Now(),
		hopNotice:     map[string]time.Time{},
		agentNotice:   map[string]time.Time{},
		offlineSince:  map[string]offlineState{},
	}
	s.wk = newWaker(s)
	s.loadDispatchMode()
	s.upd = cfg.Updater
	if cfg.FetchBlocked == nil {
		cfg.FetchBlocked = tools.DefaultBlocked
	}
	s.cfg.FetchBlocked = cfg.FetchBlocked
	s.fetcher = tools.NewFetcher(cfg.FetchBlocked)
	s.mcpc = tools.NewMCPClient(s.upstreamBlocked())
	s.upSess = map[string]*tools.MCPSession{}
	if cfg.Data != "" {
		if key, err := store.LoadOrCreateSecret(cfg.Data); err != nil {
			s.secretErr = err.Error()
			s.log.Error("实例密钥 secret.key 不可用，管理页不能保存搜索 key 和 MCP 服务器的 header：" + err.Error())
		} else {
			s.secret = key
		}
	} else {
		s.secretErr = "没有数据目录" // i18n-ignore: shown inside a translated error (toolcfg.go), operator detail
	}
	s.loadLang()
	if err := s.loadTools(); err != nil {
		s.log.Error("读取工具设置失败", "err", err)
	}
	if _, e := s.currentSearcher(); e != "" {
		s.log.Error("搜索服务配置有误，web_search 不可用：" + e)
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler { return s.mux }

// Close stops pending wakes and drops SSE connections.
func (s *Server) Close() {
	s.wk.stop()
	s.work.stop()
	s.hub.closeAll()
}

// Run serves HTTP until ctx is cancelled, with the cleanup loop in the background.
func (s *Server) Run(ctx context.Context) error {
	if err := s.firstStart(); err != nil {
		return err
	}
	s.checkFilesDir()
	bgCtx, bgCancel := context.WithCancel(ctx)
	s.bgCancel = bgCancel
	defer bgCancel()
	s.bgWG.Go(func() { s.cleanupLoop(bgCtx) })
	s.bgWG.Go(func() { s.systemMonitorLoop(bgCtx) })
	s.bgWG.Go(func() { s.opsLoop(bgCtx) })
	s.bgWG.Go(func() { s.backfillDefaultSchedules(bgCtx) })
	s.bgWG.Go(func() { s.renameWorkspaces(bgCtx) })
	s.bgWG.Go(func() { s.sweepEmptyWorkspaces(bgCtx) }) // v1.6.2: workspaces left behind by an org change before this version
	srv := &http.Server{Addr: s.cfg.Listen, Handler: s.mux, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	s.httpSrv = srv
	s.bgWG.Go(func() { s.updateLoop(bgCtx) })
	if self := update.Detect(version); self.Installed {
		s.bgWG.Go(func() { update.HealthyAfter(s.cfg.Data, version, time.Minute, bgCtx.Done()) })
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	s.log.Info("pichat listening", "addr", s.cfg.Listen, "url", s.cfg.PublicURL, "version", version)
	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) && s.restarting.Load() {
			select {} // restartInto shuts down and execs the new binary
		}
		bgCancel()
		s.Close()
		s.waitBG(5 * time.Second)
		return err
	case <-ctx.Done():
		bgCancel()
		s.Close()
		s.waitBG(5 * time.Second)
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := srv.Shutdown(sctx)
		// A clean stop (docker restart, SIGTERM) is not a failed start: don't let it trip the boot guard.
		if self := update.Detect(version); self.Installed {
			update.MarkHealthy(s.cfg.Data, version)
		}
		return err
	}
}

func (s *Server) firstStart() error {
	var n int
	if err := s.db.R.QueryRow(`SELECT COUNT(*) FROM principals WHERE kind='human'`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	url, err := s.AdminLink()
	if err != nil {
		return err
	}
	s.log.Info("还没有任何用户。用这个一次性链接注册管理员（1 小时内有效）", "url", url)
	fmt.Println("管理员注册链接：" + url) // i18n-ignore: operator console
	return nil
}

// AdminLink creates a one-time admin invite valid for one hour.
func (s *Server) AdminLink() (string, error) {
	code := store.RandString(15)
	if _, err := s.db.W.Exec(`INSERT INTO invites(hash,kind,max_uses,expires_at,created_at) VALUES(?,?,1,?,?)`,
		store.Hash(code), "admin", now()+time.Hour.Milliseconds(), now()); err != nil {
		return "", err
	}
	return s.cfg.PublicURL + "/#/redeem/" + code, nil
}

func now() int64 { return time.Now().UnixMilli() }

// ---- errors and JSON ----

type apiError struct {
	status    int
	code, msg string // msg is the Chinese text; text(lang) translates it
	format    string
	args      []any
	extra     map[string]any
}

func (e *apiError) Error() string { return e.code + ": " + e.msg }

// text is the message in lang (v1.4.0): the format string is looked up in the English messages.
func (e *apiError) text(lang string) string {
	if e.format == "" || lang != "en" {
		return e.msg
	}
	return i18n.T(lang, e.format, e.args...)
}

func errf(status int, code, format string, args ...any) *apiError {
	return &apiError{status: status, code: code, msg: fmt.Sprintf(format, args...), format: format, args: args}
}

func (e *apiError) with(k string, v any) *apiError {
	if e.extra == nil {
		e.extra = map[string]any{}
	}
	e.extra[k] = v
	return e
}

var (
	errUnauthorized = func() *apiError { return errf(401, "unauthorized", "未登录或 token 无效") }
	errForbidden    = func() *apiError { return errf(403, "forbidden", "没有权限") }
	errNotFound     = func() *apiError { return errf(404, "not_found", "不存在") }
)

func badRequest(format string, args ...any) *apiError {
	return errf(400, "bad_request", format, args...)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) waitBG(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		s.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		s.log.Warn("等待后台任务退出超时", "timeout", timeout)
	}
}

func (s *Server) writeErr(w http.ResponseWriter, lang string, err error) {
	if errors.Is(err, context.Canceled) {
		s.log.Debug("request canceled", "err", err)
		return
	}
	var ae *apiError
	if !errors.As(err, &ae) {
		s.log.Error("internal error", "err", err)
		ae = errf(500, "internal", "服务器内部错误")
	}
	body := map[string]any{"code": ae.code, "message": ae.text(lang)}
	for k, v := range ae.extra {
		body[k] = v
	}
	writeJSON(w, ae.status, map[string]any{"error": body})
}

type obj = map[string]any

// ---- routing ----

const (
	pub = 1 << iota
	human
	agentTok // long-lived agent token
	runGroup // restricted run token (scoped to one group)
	runCmd   // commander run token
	adminOnly
	runAny = runGroup | runCmd
	anyone = human | agentTok | runAny
)

type ctx struct {
	w    http.ResponseWriter
	r    *http.Request
	a    *actor
	lang string // zh | en: the caller's language (v1.4.0)
}

// t formats a message in the caller's language.
func (c *ctx) t(format string, args ...any) string { return i18n.T(c.lang, format, args...) }

func (c *ctx) decode(v any) error {
	if c.r.Body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(c.r.Body, 1<<20))
	if err != nil {
		return badRequest("读取请求失败")
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return badRequest("JSON 格式错误：%v", err)
	}
	return nil
}

type hfunc func(c *ctx) (any, error)

func (s *Server) handle(pattern string, access int, f hfunc) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		a, err := s.authenticate(w, r)
		lang := s.reqLang(r, a)
		if err != nil && access&pub == 0 {
			s.writeErr(w, lang, err)
			return
		}
		if a == nil && access&pub == 0 {
			s.writeErr(w, lang, errUnauthorized())
			return
		}
		if a != nil && access&pub == 0 && !a.allowed(access) {
			s.writeErr(w, lang, errForbidden())
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			if err := checkCSRF(r); err != nil {
				s.writeErr(w, lang, err)
				return
			}
		}
		res, err := f(&ctx{w: w, r: r, a: a, lang: lang})
		if err != nil {
			s.writeErr(w, lang, err)
			return
		}
		if res != nil {
			writeJSON(w, 200, res)
		}
	})
}

func checkCSRF(r *http.Request) error {
	ct := r.Header.Get("Content-Type")
	if (strings.HasPrefix(ct, "multipart/form-data") && r.URL.Path == "/api/v1/files") ||
		(r.Method == "PUT" && ct == "application/octet-stream" && strings.HasPrefix(r.URL.Path, "/api/v1/file-uploads/") && r.Header.Get("X-Pichat-Chunk") != "") {
		if o := r.Header.Get("Origin"); o != "" {
			if i := strings.Index(o, "://"); i < 0 || o[i+3:] != r.Host {
				return errf(403, "forbidden", "Origin 不匹配")
			}
		}
		return nil
	}
	if !strings.HasPrefix(ct, "application/json") {
		return errf(400, "bad_request", "需要 Content-Type: application/json")
	}
	return nil
}

// clientIP returns the peer address, or for trusted proxies the rightmost
// X-Forwarded-For entry that is not itself a trusted proxy.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil || !inNets(ip, s.cfg.TrustedProxies) {
		return host
	}
	parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		p := strings.TrimSpace(parts[i])
		pip := net.ParseIP(p)
		if pip == nil {
			break
		}
		host = p
		if !inNets(pip, s.cfg.TrustedProxies) {
			break
		}
	}
	return host
}

// webhookClient refuses redirects and connections to internal addresses not in allow.
func webhookClient(allow []*net.IPNet) *http.Client {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if ip == nil || (inNets(ip, internalNets) && !inNets(ip, allow)) {
			return fmt.Errorf("不允许访问内部地址 %s（可用 PICHAT_WEBHOOK_ALLOW 放行）", host)
		}
		return nil
	}}
	return &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{DialContext: d.DialContext, Proxy: nil, MaxIdleConns: 4, IdleConnTimeout: time.Minute, TLSHandshakeTimeout: 5 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// ---- small db helpers ----

type querier interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
	Exec(query string, args ...any) (sql.Result, error)
}

// A client disconnect can interrupt pool acquisition. Once the snapshot is
// open, check the request between queries instead of rolling back under Scan.
func (s *Server) beginSnapshot(req context.Context) (*sql.Tx, func(), error) {
	if err := req.Err(); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	stop := context.AfterFunc(req, cancel)
	tx, err := s.db.R.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	stop()
	if err != nil {
		cancel()
		return nil, nil, err
	}
	release := func() {
		tx.Rollback()
		cancel()
	}
	if err := req.Err(); err != nil {
		release()
		return nil, nil, err
	}
	return tx, release, nil
}

// tx runs f in a write transaction; post-commit actions are run afterwards in order.
func (s *Server) tx(f func(tx *sql.Tx, after *[]func()) error) error {
	t, err := s.db.W.Begin()
	if err != nil {
		return err
	}
	defer t.Rollback() // no-op after Commit; releases the writer on error or panic
	var after []func()
	if err := f(t, &after); err != nil {
		return err
	}
	if err := t.Commit(); err != nil {
		return err
	}
	for _, fn := range after {
		fn()
	}
	return nil
}

func scanStrings(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func notFoundIf(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound()
	}
	return err
}
