package update

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rsagent/internal/msg"
)

// 由控制端送来安装文件（R-012）：控制端给出发布清单，本机挑出自己需要的文件，控制端逐个送来，按清单里的
// SHA-256 校验。选哪些文件由本机决定，控制端不必了解各平台的差别。

// Offer 接受一份发布清单，返回还缺的文件；已经齐全时为空。
func (u *Updater) Offer(m Manifest) ([]PkgFile, error) {
	if m.Version == "" {
		return nil, msg.UpdateBadManifest()
	}
	if !Newer(u.Status().Current, m.Version) {
		return nil, msg.UpdateUpToDate()
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.st.Downloading || u.st.Installing {
		return nil, msg.UpdateInProgress()
	}
	l := Latest{Version: m.Version, Notes: m.Notes, PublishedAt: m.PublishedAt}
	files := []PkgFile{}
	if mgr := u.st.PackageManager; mgr != "" {
		pkgs, err := latestPackages(&m, mgr)
		if err != nil {
			return nil, err
		}
		files, l.Packages = pkgs, pkgs
		for _, f := range pkgs {
			l.Size += f.Size
		}
		l.URL, l.SHA256 = pkgs[0].URL, pkgs[0].SHA256
	} else {
		a, ok := m.Assets[Platform()]
		if !ok {
			return nil, msg.UpdateNoBuild(Platform())
		}
		l.URL, l.SHA256, l.Size = a.URL, strings.ToLower(a.SHA256), a.Size
		files = append(files, PkgFile{Name: "rsagent-" + sanitize(m.Version) + downloadSuffix, URL: a.URL, SHA256: l.SHA256, Size: a.Size})
	}
	for _, f := range files {
		if len(f.SHA256) != 64 { // 没有校验值的清单不能用来接收别人送来的文件
			return nil, msg.UpdateBadManifest()
		}
	}
	u.st.Latest, u.st.Available, u.offered = &l, true, files
	if d := u.st.Downloaded; d != nil && d.Version == m.Version && VerifyFile(d.File, d.SHA256) == nil {
		return []PkgFile{}, nil
	}
	return files, nil
}

// Receive 收下一个文件。最后一个收齐后，这个版本就可以安装。
func (u *Updater) Receive(sum string, r io.Reader) error {
	u.mu.Lock()
	files, version := u.offered, ""
	if u.st.Latest != nil {
		version = u.st.Latest.Version
	}
	u.mu.Unlock()
	i := 0
	for i < len(files) && files[i].SHA256 != sum {
		i++
	}
	if i == len(files) {
		return msg.UpdateCheckFirst()
	}
	if err := os.MkdirAll(u.dir, 0o755); err != nil {
		return err
	}
	f, dst := files[i], filepath.Join(u.dir, files[i].Name)
	tmp, err := os.CreateTemp(u.dir, "receive-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	limit := f.Size
	if limit <= 0 {
		limit = 1 << 30
	}
	_, err = io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, limit+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return msg.UpdateDownloadFailed().With(err)
	}
	if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return msg.UpdateBadFile()
	}
	_ = os.Remove(dst)
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return err
	}
	if err := os.Chmod(dst, 0o755); err != nil {
		return err
	}
	// 收齐了没有
	p := Pending{Version: version, File: filepath.Join(u.dir, files[0].Name), SHA256: files[0].SHA256, DownloadedAt: time.Now()}
	for _, f := range files {
		path := filepath.Join(u.dir, f.Name)
		if VerifyFile(path, f.SHA256) != nil {
			return nil
		}
		p.Size += f.Size
		if u.Status().PackageManager != "" {
			p.Packages = append(p.Packages, path)
		}
	}
	if err := WritePending(filepath.Dir(u.dir), p); err != nil {
		return err
	}
	u.mu.Lock()
	u.st.Downloaded = &p
	u.mu.Unlock()
	u.log.Info("update received", "version", p.Version, "size", p.Size)
	u.emit()
	return nil
}
