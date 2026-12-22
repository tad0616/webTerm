package api

// SSH keys belong to a login account on a machine (user@host:port), not to a
// WebTerm host entry: many entries (sites) may point at the same machine and
// share one ~/.ssh/authorized_keys. Everything on the "SSH 金鑰" page therefore
// works per account: install/verify/mode apply to every entry of the account,
// and an entry added later inherits the account's setting.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"webterm/internal/ssh"
	"webterm/internal/store"
)

// sshAccountKey identifies the login account. Entries reached through different
// jump hosts are kept apart: the same private IP may be a different machine.
func sshAccountKey(h *store.Host, byID map[int64]*store.Host) string {
	var b strings.Builder
	seen := map[int64]bool{}
	for cur := h; cur != nil && !seen[cur.ID]; cur = byID[cur.JumpHostID] {
		seen[cur.ID] = true
		if b.Len() > 0 {
			b.WriteString(" via ")
		}
		fmt.Fprintf(&b, "%s@%s:%d", strings.TrimSpace(cur.Username), strings.ToLower(strings.TrimSpace(cur.Hostname)), cur.Port)
		if cur.JumpHostID == 0 {
			break
		}
	}
	return b.String()
}

func sshAccountLabel(h *store.Host) string {
	return fmt.Sprintf("%s@%s:%d", h.Username, h.Hostname, h.Port)
}

type sshAccount struct {
	Key   string
	Hosts []*store.Host // in host-list order, never empty
}

func groupSSHAccounts(hosts []store.Host) []*sshAccount {
	byID := make(map[int64]*store.Host, len(hosts))
	for i := range hosts {
		byID[hosts[i].ID] = &hosts[i]
	}
	idx := map[string]*sshAccount{}
	out := []*sshAccount{}
	for i := range hosts {
		k := sshAccountKey(&hosts[i], byID)
		a := idx[k]
		if a == nil {
			a = &sshAccount{Key: k}
			idx[k] = a
			out = append(out, a)
		}
		a.Hosts = append(a.Hosts, &hosts[i])
	}
	return out
}

// accountOf returns the account that contains host h (h alone if lookup fails).
func (s *Server) accountOf(userID int64, h *store.Host) *sshAccount {
	hosts, err := s.store.ListHosts(userID)
	if err == nil {
		for _, a := range groupSSHAccounts(hosts) {
			for _, x := range a.Hosts {
				if x.ID == h.ID {
					return a
				}
			}
		}
	}
	return &sshAccount{Key: sshAccountLabel(h), Hosts: []*store.Host{h}}
}

// mode is the account's login mode. Entries normally agree; when they do not
// (set before this was per account, or an entry was added later) key_preferred
// wins, because it still falls back to the password and cannot lock anyone out.
func (a *sshAccount) mode() string {
	m := ""
	for _, h := range a.Hosts {
		switch h.KeyMode {
		case ssh.KeyModePreferred:
			return ssh.KeyModePreferred
		case ssh.KeyModeOnly:
			m = ssh.KeyModeOnly
		}
	}
	return m
}

// installs merges the entries' records: the newest record per key wins.
func (a *sshAccount) installs(byHost map[int64][]store.HostKeyInstall) []store.HostKeyInstall {
	latest := func(i store.HostKeyInstall) time.Time {
		t := i.InstalledAt
		for _, p := range []*time.Time{i.VerifiedAt, i.RemovedAt} {
			if p != nil && p.After(t) {
				t = *p
			}
		}
		return t
	}
	best := map[int64]store.HostKeyInstall{}
	for _, h := range a.Hosts {
		for _, i := range byHost[h.ID] {
			if cur, ok := best[i.KeyID]; !ok || latest(i).After(latest(cur)) {
				best[i.KeyID] = i
			}
		}
	}
	out := make([]store.HostKeyInstall, 0, len(best))
	for _, i := range best {
		out = append(out, i)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].KeyID < out[j].KeyID })
	return out
}

func (a *sshAccount) verified(keyID int64, byHost map[int64][]store.HostKeyInstall) bool {
	for _, i := range a.installs(byHost) {
		if i.KeyID == keyID {
			return i.VerifiedAt != nil && i.RemovedAt == nil
		}
	}
	return false
}

// auth merges login status: the most recent login, with counters summed.
func (a *sshAccount) auth(status map[int64]store.HostAuthStatus) *store.HostAuthStatus {
	var out *store.HostAuthStatus
	var fallbacks, keyOK int64
	var lastFB *time.Time
	for _, h := range a.Hosts {
		st, ok := status[h.ID]
		if !ok {
			continue
		}
		fallbacks += st.FallbackCount
		keyOK += st.KeyOKCount
		if st.LastFallbackAt != nil && (lastFB == nil || st.LastFallbackAt.After(*lastFB)) {
			lastFB = st.LastFallbackAt
		}
		if out == nil || (st.LastAt != nil && (out.LastAt == nil || st.LastAt.After(*out.LastAt))) {
			c := st
			out = &c
		}
	}
	if out != nil {
		out.FallbackCount, out.KeyOKCount, out.LastFallbackAt = fallbacks, keyOK, lastFB
	}
	return out
}

// representative picks the entry whose stored login is used for install/test:
// the latest successful login first, then one with credentials.
func (a *sshAccount) representative(status map[int64]store.HostAuthStatus) *store.Host {
	best := a.Hosts[0]
	rank := func(h *store.Host) (int, time.Time) {
		st, ok := status[h.ID]
		hasCred := h.PasswordEnc != "" || h.PrivateKeyEnc != ""
		switch {
		case ok && st.LastError == "" && st.LastAt != nil && hasCred:
			return 2, *st.LastAt
		case hasCred && !(ok && st.LastError != ""):
			return 1, time.Time{}
		}
		return 0, time.Time{}
	}
	br, bt := rank(best)
	for _, h := range a.Hosts[1:] {
		if r, t := rank(h); r > br || (r == br && t.After(bt)) {
			best, br, bt = h, r, t
		}
	}
	return best
}

func installsByHost(list []store.HostKeyInstall) map[int64][]store.HostKeyInstall {
	m := map[int64][]store.HostKeyInstall{}
	for _, i := range list {
		m[i.HostID] = append(m[i.HostID], i)
	}
	return m
}

// setAccountMode stores the mode on every entry of the account in one transaction.
func (s *Server) setAccountMode(userID int64, a *sshAccount, mode string) error {
	ids := make([]int64, 0, len(a.Hosts))
	for _, h := range a.Hosts {
		ids = append(ids, h.ID)
	}
	if err := s.store.SetHostsKeyMode(userID, ids, mode); err != nil {
		return err
	}
	for _, id := range ids {
		s.sftp.Invalidate(userID, id)
	}
	return nil
}
