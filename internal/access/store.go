package access

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/secret"
)

const (
	tokenPrefix    = "rst_"
	rejectCooldown = time.Minute
	pendingTTL     = 2 * time.Minute  // 控制端每几秒重试一次，这么久没来就是走了
	pendingOnceTTL = 10 * time.Minute // 浏览器与串口工具不会自己重试，留久一些
	maxPending     = 32
	maxPendingFrom = 4                // 同一来源最多列出几个，免得一个来源换着证书占满
	onceUnused     = 10 * time.Minute // 单次授权后这么久没有连来就失效
	onceGrace      = time.Minute      // 单次授权的设备全部断开后留这么久，网络闪断、浏览器换连接不算结束
	lastSeenEvery  = time.Hour        // 最近使用时间最多这么久写一次盘
	maxNameLen     = 64
)

// Peer 是通过认证的设备。
type Peer struct {
	ID      string `json:"id"` // 信任名单条目的编号；凭地址直接进来的为公钥
	Name    string `json:"name"`
	Channel string `json:"channel"`
	peerKey string
	open    bool // 因新设备不需授权而进来的，没有单独授权过
}

// Entry 是信任名单中的一条：一台设备，或一个令牌。
type Entry struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	PeerKey   string    `json:"peerKey,omitempty"`   // 设备的身份，写法见 link.ChannelOfKey
	TokenHash string    `json:"tokenHash,omitempty"` // 令牌的 SHA-256，明文只在新建时返回一次
	Blocked   bool      `json:"blocked,omitempty"`
	Created   time.Time `json:"created"`
	LastSeen  time.Time `json:"lastSeen,omitzero"`

	Once  bool      `json:"-"` // 单次授权：只在内存中，断开后失效
	until time.Time // 单次授权失效的时间；正连着时为零值
}

// Pending 是等待批准的控制端，只在内存中。
type Pending struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"` // 对方自报的电脑名；tailnet 的设备为节点名
	Channel string    `json:"channel"`
	Key     string    `json:"key,omitempty"` // 供核对的指纹
	Since   time.Time `json:"since"`
	peerKey string
	source  string
	until   time.Time
}

// store 是信任名单与待批准列表。认证的全部规则都在 authorize。
type store struct {
	path string
	now  func() time.Time // 测试时替换

	mu       sync.Mutex
	entries  []Entry
	pending  map[string]*Pending  // 公钥 → 待批准
	cooldown map[string]time.Time // 公钥，或被手动断开的 Peer.ID → 冷却结束时间
	savedAt  time.Time
}

func openStore(dir string) (*store, error) {
	s := &store{path: filepath.Join(dir, "trusted.dat"), now: time.Now, pending: map[string]*Pending{}, cooldown: map[string]time.Time{}}
	if err := secret.ReadJSON(s.path, &s.entries); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *store) dir() string { return filepath.Dir(s.path) }

func (s *store) saveLocked() error {
	s.savedAt = s.now()
	kept := slices.DeleteFunc(slices.Clone(s.entries), func(e Entry) bool { return e.Once })
	return secret.WriteJSON(s.path, kept)
}

func randomID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(t)))
	return hex.EncodeToString(h[:])
}

// cleanName 去掉对方自报名称里的控制字符并限制长度。
func cleanName(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > maxNameLen {
		s = string(r[:maxNameLen])
	}
	return s
}

// request 是一次连入的请求。
type request struct {
	channel string
	peerKey string // 通道认定的身份；旧版本的直连控制端没有
	token   string
	name    string
	open    bool   // 不必批准
	once    bool   // 对方不会自己重试
	source  string // 直连的来源地址，用于限制待批准的数量
}

// authorize 决定一条连接能否通过。返回的 Code 为空表示通过。
func (s *store) authorize(q request) (Peer, link.Code) {
	channel, peerKey, token, open := q.channel, q.peerKey, q.token, q.open
	name := cleanName(q.name)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.expireLocked(now)
	key := s.findLocked(func(e *Entry) bool { return peerKey != "" && e.PeerKey == peerKey })
	if key != nil && key.Blocked {
		return Peer{}, link.CodeBlocked
	}
	if token != "" {
		h := hashToken(token)
		e := s.findLocked(func(e *Entry) bool {
			return e.TokenHash != "" && subtle.ConstantTimeCompare([]byte(e.TokenHash), []byte(h)) == 1
		})
		if e == nil {
			return Peer{}, link.CodeTokenInvalid
		}
		return s.passLocked(e, q, now)
	}
	if peerKey == "" {
		return Peer{}, link.CodeTokenRequired
	}
	if key != nil {
		return s.passLocked(key, q, now)
	}
	if name == "" {
		name = link.ShortKey(peerKey)
	}
	if now.Before(s.cooldown[peerKey]) {
		return Peer{}, link.CodeRejected
	}
	if open {
		return Peer{ID: peerKey, Name: name, Channel: channel, peerKey: peerKey, open: true}, ""
	}
	p := s.pending[peerKey]
	if p == nil {
		same := 0
		for _, x := range s.pending {
			if q.source != "" && x.source == q.source {
				same++
			}
		}
		if len(s.pending) >= maxPending || same >= maxPendingFrom {
			return Peer{}, link.CodeBusy
		}
		p = &Pending{ID: randomID(), Channel: channel, Key: link.KeyLabel(peerKey), Since: now, peerKey: peerKey, source: q.source}
		s.pending[peerKey] = p
	}
	p.Name, p.until = name, now.Add(pendingTTL)
	if q.once {
		p.until = now.Add(pendingOnceTTL)
	}
	return Peer{}, link.CodePairingRequired
}

// passLocked 放行信任名单中的一条；刚被手动断开的仍要等冷却结束。
func (s *store) passLocked(e *Entry, q request, now time.Time) (Peer, link.Code) {
	if now.Before(s.cooldown[e.ID]) {
		return Peer{}, link.CodeRejected
	}
	s.seenLocked(e, now)
	return Peer{ID: e.ID, Name: e.Name, Channel: q.channel, peerKey: q.peerKey}, ""
}

// trusted 复查一个已通过认证的控制端现在是否仍被信任。
func (s *store) trusted(p Peer, open bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	if s.now().Before(s.cooldown[p.ID]) {
		return false
	}
	if p.peerKey != "" && s.findLocked(func(e *Entry) bool { return e.PeerKey == p.peerKey && e.Blocked }) != nil {
		return false
	}
	if p.open {
		// 改为需批准之后，已单独批准过的仍然有效
		return open || s.findLocked(func(e *Entry) bool { return e.PeerKey == p.peerKey && !e.Blocked }) != nil
	}
	return s.findLocked(func(e *Entry) bool { return e.ID == p.ID && !e.Blocked }) != nil
}

// busy 与 idle 在一台设备有连接、全部断开时调用，单次授权据此计时。idle 返回它是不是单次授权。
func (s *store) busy(id string)      { s.onceUntil(id, time.Time{}) }
func (s *store) idle(id string) bool { return s.onceUntil(id, s.now().Add(onceGrace)) }

// endOnce 立即结束单次授权：手动断开的，再连要重新授权。
func (s *store) endOnce(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = slices.DeleteFunc(s.entries, func(e Entry) bool { return e.Once && e.ID == id })
}

func (s *store) onceUntil(id string, until time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.findLocked(func(e *Entry) bool { return e.ID == id && e.Once })
	if e == nil {
		return false
	}
	e.until = until
	return true
}

// hold 在冷却时间内拒绝一个控制端。
func (s *store) hold(peerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cooldown[peerID] = s.now().Add(rejectCooldown)
}

func (s *store) release(peerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cooldown, peerID)
}

func (s *store) findLocked(match func(*Entry) bool) *Entry {
	for i := range s.entries {
		if match(&s.entries[i]) {
			return &s.entries[i]
		}
	}
	return nil
}

func (s *store) seenLocked(e *Entry, now time.Time) {
	e.LastSeen = now
	if now.Sub(s.savedAt) > lastSeenEvery {
		_ = s.saveLocked()
	}
}

func (s *store) expireLocked(now time.Time) {
	s.entries = slices.DeleteFunc(s.entries, func(e Entry) bool { return e.Once && !e.until.IsZero() && now.After(e.until) })
	for k, p := range s.pending {
		if now.After(p.until) {
			delete(s.pending, k)
		}
	}
	for k, until := range s.cooldown {
		if now.After(until) {
			delete(s.cooldown, k)
		}
	}
}

func (s *store) isBlocked(peerKey string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.findLocked(func(e *Entry) bool { return e.PeerKey == peerKey && e.Blocked }) != nil
}

// trust 批准一台还没有单独批准过的设备；已在名单中的不变。
func (s *store) trust(p Peer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !p.open || s.findLocked(func(e *Entry) bool { return e.PeerKey == p.peerKey }) != nil {
		return nil
	}
	s.entries = append(s.entries, Entry{ID: randomID(), Name: p.Name, PeerKey: p.peerKey, Created: s.now()})
	if err := s.saveLocked(); err != nil {
		s.entries = s.entries[:len(s.entries)-1]
		return err
	}
	return nil
}

// 对待批准的控制端的决定。
const (
	DecideApprove = "approve"
	DecideOnce    = "once"   // 只放行这一次，断开后失效
	DecideReject  = "reject" // 冷却一分钟后可以再次请求
	DecideBlock   = "block"
)

// decide 处理一条待批准的请求，返回它的公钥。
func (s *store) decide(id, decision string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.expireLocked(now)
	var p *Pending
	for _, x := range s.pending {
		if x.ID == id {
			p = x
		}
	}
	if p == nil {
		return "", msg.AccessPendingExpired()
	}
	switch decision {
	case DecideReject:
		s.cooldown[p.peerKey] = now.Add(rejectCooldown)
	case DecideOnce:
		s.entries = append(s.entries, Entry{ID: randomID(), Name: p.Name, PeerKey: p.peerKey, Created: now, Once: true, until: now.Add(onceUnused)})
	case DecideApprove, DecideBlock:
		s.entries = append(s.entries, Entry{ID: randomID(), Name: p.Name, PeerKey: p.peerKey, Created: now, Blocked: decision == DecideBlock})
		if err := s.saveLocked(); err != nil {
			s.entries = s.entries[:len(s.entries)-1]
			return "", err
		}
	default:
		return "", msg.AccessBadDecision()
	}
	delete(s.pending, p.peerKey)
	return p.peerKey, nil
}

// newToken 新建令牌，返回只出现这一次的明文。
func (s *store) newToken(name string) (Entry, string, error) {
	if name = cleanName(name); name == "" {
		return Entry{}, "", msg.AccessTokenNameRequired()
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	e := Entry{ID: randomID(), Name: name, TokenHash: hashToken(token), Created: s.now()}
	s.entries = append(s.entries, e)
	if err := s.saveLocked(); err != nil {
		s.entries = s.entries[:len(s.entries)-1]
		return Entry{}, "", err
	}
	return e, token, nil
}

// remove 移除一条：吊销信任或令牌，或解除拉黑。
func (s *store) remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, e := range s.entries {
		if e.ID != id {
			continue
		}
		old := s.entries
		s.entries = append(append([]Entry{}, old[:i]...), old[i+1:]...)
		if err := s.saveLocked(); err != nil {
			s.entries = old
			return err
		}
		return nil
	}
	return msg.AccessGrantNotFound()
}

func (s *store) snapshot() ([]Entry, []Pending) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	entries := append([]Entry{}, s.entries...)
	pending := make([]Pending, 0, len(s.pending))
	for _, p := range s.pending {
		pending = append(pending, *p)
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].Since.Before(pending[j].Since) })
	return entries, pending
}
