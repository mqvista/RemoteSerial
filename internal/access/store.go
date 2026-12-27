package access

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"path/filepath"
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
	pendingTTL     = 2 * time.Minute // 控制端每几秒重试一次，这么久没来就是走了
	maxPending     = 32
	lastSeenEvery  = time.Hour // 最近使用时间最多这么久写一次盘
	maxNameLen     = 64
)

// Peer 是通过认证的控制端。
type Peer struct {
	ID      string `json:"id"` // 信任名单条目的编号；凭地址直接进来的为公钥
	Name    string `json:"name"`
	Channel string `json:"channel"`
	peerKey string
	open    bool // 凭「持有地址即可连接」进来的
	tailnet bool // 由 tailnet 白名单认证，不在信任名单中
}

// Entry 是信任名单中的一条：一个 Tailcat 公钥，或一个令牌。
type Entry struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	PeerKey   string    `json:"peerKey,omitempty"`   // Tailcat 公钥
	TokenHash string    `json:"tokenHash,omitempty"` // 令牌的 SHA-256，明文只在新建时返回一次
	Blocked   bool      `json:"blocked,omitempty"`
	Created   time.Time `json:"created"`
	LastSeen  time.Time `json:"lastSeen,omitzero"`
}

// Pending 是等待批准的控制端，只在内存中。
type Pending struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"` // 对方自报的电脑名
	Key     string    `json:"key"`  // 缩短的公钥，供核对
	Since   time.Time `json:"since"`
	peerKey string
	last    time.Time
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
	return secret.WriteJSON(s.path, s.entries)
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

// authorize 决定一条连接能否通过。peerKey 是 Tailcat 隧道认定的公钥，直连为空；
// open 表示持有 Tailcat 地址即可连接。返回的 Code 为空表示通过。
func (s *store) authorize(channel, peerKey, token, name string, open bool) (Peer, link.Code) {
	name = cleanName(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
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
		return s.passLocked(e, channel, peerKey, now)
	}
	if peerKey == "" {
		return Peer{}, link.CodeTokenRequired
	}
	if key != nil {
		return s.passLocked(key, channel, peerKey, now)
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
	s.expireLocked(now)
	p := s.pending[peerKey]
	if p == nil {
		if len(s.pending) >= maxPending {
			return Peer{}, link.CodeBusy
		}
		p = &Pending{ID: randomID(), Key: link.ShortKey(peerKey), Since: now, peerKey: peerKey}
		s.pending[peerKey] = p
	}
	p.Name, p.last = name, now
	return Peer{}, link.CodePairingRequired
}

// passLocked 放行信任名单中的一条；刚被手动断开的仍要等冷却结束。
func (s *store) passLocked(e *Entry, channel, peerKey string, now time.Time) (Peer, link.Code) {
	if now.Before(s.cooldown[e.ID]) {
		return Peer{}, link.CodeRejected
	}
	s.seenLocked(e, now)
	return Peer{ID: e.ID, Name: e.Name, Channel: channel, peerKey: peerKey}, ""
}

// trusted 复查一个已通过认证的控制端现在是否仍被信任。
func (s *store) trusted(p Peer, open bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.now().Before(s.cooldown[p.ID]) {
		return false
	}
	if p.tailnet {
		return true
	}
	if p.peerKey != "" && s.findLocked(func(e *Entry) bool { return e.PeerKey == p.peerKey && e.Blocked }) != nil {
		return false
	}
	if p.open {
		return open
	}
	return s.findLocked(func(e *Entry) bool { return e.ID == p.ID && !e.Blocked }) != nil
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
	for k, p := range s.pending {
		if now.Sub(p.last) > pendingTTL {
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

// 对待批准的控制端的决定。
const (
	DecideApprove = "approve"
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
