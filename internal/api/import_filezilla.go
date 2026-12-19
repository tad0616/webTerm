package api

import (
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"webterm/internal/auth"
	"webterm/internal/crypto"
	"webterm/internal/store"
)

type fileZillaImportRequest struct {
	Content string `json:"content"`
	Preview bool   `json:"preview"`
}

type fileZillaParsedHost struct {
	Name            string `json:"name"`
	GroupName       string `json:"group_name"`
	Hostname        string `json:"hostname"`
	Port            int    `json:"port"`
	Username        string `json:"username"`
	HasPassword     bool   `json:"has_password"`
	PasswordCrypted bool   `json:"password_crypted"`
	LocalDir        string `json:"local_dir"`
	RemoteDir       string `json:"remote_dir"`
	Notes           string `json:"notes"`
	Action          string `json:"action"` // "create" | "merge" | "skip"
	MergeTargetID   int64  `json:"merge_target_id,omitempty"`
	MergeTargetName string `json:"merge_target_name,omitempty"`
	MergeDetails    string `json:"merge_details,omitempty"`

	password string // never serialized
}

type fileZillaImportResponse struct {
	Preview      bool                  `json:"preview"`
	TotalServers int                   `json:"total_servers"`
	SFTPCount    int                   `json:"sftp_count"`
	SkippedOther int                   `json:"skipped_other"`
	CreateCount  int                   `json:"create_count"`
	MergeCount   int                   `json:"merge_count"`
	SkipCount    int                   `json:"skip_count"`
	Hosts        []fileZillaParsedHost `json:"hosts"`
}

func (s *Server) handleImportFileZilla(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())

	r.Body = http.MaxBytesReader(nil, r.Body, 5<<20)
	var req fileZillaImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeError(w, http.StatusBadRequest, "請選擇 FileZilla XML 設定檔或貼上內容")
		return
	}

	rawServers, err := parseFileZillaXML(req.Content)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("無法解析 FileZilla XML：%v", err))
		return
	}

	existingHosts, err := s.store.ListHosts(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取現有主機清單失敗")
		return
	}

	// Keep an in-memory mutable copy for accurate matching during preview & batch apply.
	current := make([]store.Host, len(existingHosts))
	copy(current, existingHosts)

	parsed := make([]fileZillaParsedHost, 0)
	skippedOther := 0
	createCount := 0
	mergeCount := 0
	skipCount := 0

	for _, srv := range rawServers {
		// FileZilla Protocol: 1 = SFTP (SSH File Transfer Protocol).
		// Skip plain FTP (0), FTPS (3/4), WebDAV, etc.
		if srv.protocol != "1" {
			skippedOther++
			continue
		}
		if srv.hostname == "" {
			skippedOther++
			continue
		}

		item := fileZillaParsedHost{
			Name:            srv.name,
			GroupName:       srv.groupName,
			Hostname:        srv.hostname,
			Port:            srv.port,
			Username:        srv.username,
			HasPassword:     srv.password != "",
			PasswordCrypted: srv.passwordCrypted,
			LocalDir:        srv.localDir,
			RemoteDir:       srv.remoteDir,
			Notes:           srv.notes,
			password:        srv.password,
		}

		matchIdx, matchKind := findFileZillaMatch(current, item.Hostname, item.Port, item.Username, item.RemoteDir)

		// Determine if this hostname has multiple entries (either already in DB or appearing multiple times in XML).
		sameDomainCount := countSameDomain(current, item.Hostname)
		xmlDomainCount := 0
		for _, other := range rawServers {
			if other.protocol == "1" && strings.EqualFold(strings.TrimSpace(other.hostname), strings.TrimSpace(item.Hostname)) {
				xmlDomainCount++
			}
		}
		isMultiSiteDomain := sameDomainCount > 0 || xmlDomainCount > 1

		if matchIdx == -1 {
			// New host (either brand new domain, or same domain with a different remote_dir)
			item.Action = "create"
			if matchKind == "diff-remote" {
				item.GroupName = strings.TrimSpace(item.Hostname)
				item.MergeDetails = "同網域不同路徑"
			} else if isMultiSiteDomain && xmlDomainCount > 1 {
				item.GroupName = strings.TrimSpace(item.Hostname)
			}
			createCount++
			if !req.Preview {
				pwdEnc, err := crypto.EncryptString(s.cfg.MasterKey, item.password)
				if err != nil {
					writeError(w, http.StatusInternalServerError, "密碼加密失敗")
					return
				}
				created, err := s.store.CreateHost(&store.Host{
					UserID:      u.ID,
					Name:        item.Name,
					GroupName:   item.GroupName,
					Hostname:    item.Hostname,
					Port:        item.Port,
					Username:    item.Username,
					AuthType:    "password",
					PasswordEnc: pwdEnc,
					LocalDir:    item.LocalDir,
					RemoteDir:   item.RemoteDir,
					Notes:       item.Notes,
				})
				if err != nil {
					writeError(w, http.StatusInternalServerError, fmt.Sprintf("新增主機「%s」失敗", item.Name))
					return
				}
				current = append(current, *created)
			} else {
				// Track in preview snapshot so subsequent entries with same domain & same/different remote_dir match accurately.
				current = append(current, store.Host{
					Name:        item.Name,
					GroupName:   item.GroupName,
					Hostname:    item.Hostname,
					Port:        item.Port,
					Username:    item.Username,
					HasPassword: item.HasPassword,
					LocalDir:    item.LocalDir,
					RemoteDir:   item.RemoteDir,
				})
			}
			parsed = append(parsed, item)
			continue
		}

		existing := &current[matchIdx]
		needsCred := !existing.HasPassword && !existing.HasPrivateKey
		fillCred := needsCred && item.password != ""
		fillUser := needsCred && item.Username != "" && existing.Username != item.Username
		fillLocal := existing.LocalDir == "" && item.LocalDir != ""
		fillRemote := existing.RemoteDir == "" && item.RemoteDir != ""

		if fillCred || fillUser || fillLocal || fillRemote {
			item.Action = "merge"
			item.MergeTargetID = existing.ID
			item.MergeTargetName = existing.Name
			details := make([]string, 0, 3)
			if fillCred || fillUser {
				details = append(details, "補齊帳密")
			}
			if fillLocal {
				details = append(details, "本地目錄")
			}
			if fillRemote {
				details = append(details, "遠端目錄")
			}
			item.MergeDetails = strings.Join(details, "、")
			mergeCount++

			if !req.Preview {
				updatedHost := *existing
				if fillUser {
					updatedHost.Username = item.Username
				}
				if fillCred {
					pwdEnc, err := crypto.EncryptString(s.cfg.MasterKey, item.password)
					if err != nil {
						writeError(w, http.StatusInternalServerError, "密碼加密失敗")
						return
					}
					updatedHost.PasswordEnc = pwdEnc
					updatedHost.AuthType = "password"
				}
				if fillLocal {
					updatedHost.LocalDir = item.LocalDir
				}
				if fillRemote {
					updatedHost.RemoteDir = item.RemoteDir
				}
				saved, err := s.store.UpdateHost(&updatedHost)
				if err != nil {
					writeError(w, http.StatusInternalServerError, fmt.Sprintf("合併主機「%s」失敗", existing.Name))
					return
				}
				s.sftp.Invalidate(u.ID, existing.ID)
				current[matchIdx] = *saved
			} else {
				if fillCred {
					existing.HasPassword = true
				}
				if fillLocal {
					existing.LocalDir = item.LocalDir
				}
				if fillRemote {
					existing.RemoteDir = item.RemoteDir
				}
			}
		} else {
			item.Action = "skip"
			item.MergeTargetID = existing.ID
			item.MergeTargetName = existing.Name
			skipCount++
		}

		parsed = append(parsed, item)
	}

	writeJSON(w, http.StatusOK, fileZillaImportResponse{
		Preview:      req.Preview,
		TotalServers: len(rawServers),
		SFTPCount:    len(parsed),
		SkippedOther: skippedOther,
		CreateCount:  createCount,
		MergeCount:   mergeCount,
		SkipCount:    skipCount,
		Hosts:        parsed,
	})
}

func normalizeRemotePath(p string) string {
	s := strings.TrimSpace(p)
	if s == "" || s == "/" {
		return s
	}
	return strings.TrimRight(s, "/")
}

func countSameDomain(hosts []store.Host, hostname string) int {
	hLower := strings.ToLower(strings.TrimSpace(hostname))
	cnt := 0
	for i := range hosts {
		if strings.ToLower(strings.TrimSpace(hosts[i].Hostname)) == hLower {
			cnt++
		}
	}
	return cnt
}

// findFileZillaMatch returns:
// - (idx, "same-remote"): found same domain with matching remote_dir (or existing host had no remote_dir yet so we merge into it)
// - (-1, "diff-remote"): domain exists in DB, but remote_dir is different -> should create a new host grouped by domain
// - (-1, "new"): domain does not exist in DB yet
func findFileZillaMatch(hosts []store.Host, hostname string, port int, username string, remoteDir string) (int, string) {
	hLower := strings.ToLower(strings.TrimSpace(hostname))
	uLower := strings.ToLower(strings.TrimSpace(username))
	rNorm := normalizeRemotePath(remoteDir)

	domainFound := false

	// Priority 1: exact same domain + same normalized remote_dir
	for i := range hosts {
		if strings.ToLower(strings.TrimSpace(hosts[i].Hostname)) != hLower {
			continue
		}
		domainFound = true
		if normalizeRemotePath(hosts[i].RemoteDir) == rNorm && hosts[i].Port == port {
			if strings.ToLower(strings.TrimSpace(hosts[i].Username)) == uLower {
				return i, "same-remote"
			}
		}
	}
	for i := range hosts {
		if strings.ToLower(strings.TrimSpace(hosts[i].Hostname)) != hLower {
			continue
		}
		if normalizeRemotePath(hosts[i].RemoteDir) == rNorm {
			return i, "same-remote"
		}
	}

	// Priority 2: existing host on same domain has NO remote_dir yet (e.g., imported from WindTerm) -> merge into it
	for i := range hosts {
		if strings.ToLower(strings.TrimSpace(hosts[i].Hostname)) != hLower {
			continue
		}
		if strings.TrimSpace(hosts[i].RemoteDir) == "" {
			return i, "same-remote"
		}
	}

	if domainFound {
		return -1, "diff-remote"
	}
	return -1, "new"
}

type rawFZServer struct {
	name            string
	groupName       string
	hostname        string
	port            int
	protocol        string
	username        string
	password        string
	passwordCrypted bool
	localDir        string
	remoteDir       string
	notes           string
}

func parseFileZillaXML(content string) ([]rawFZServer, error) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(content, "\uFEFF"))
	if trimmed == "" {
		return nil, errors.New("檔案內容為空")
	}

	dec := xml.NewDecoder(strings.NewReader(trimmed))
	var results []rawFZServer
	var folderStack []string

	var inServer bool
	var cur rawFZServer
	var currentTag string
	var currentPassEncoding string
	var folderNameBuf strings.Builder
	var collectingFolderName bool

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("XML 格式不正確，請確認選擇的是 FileZilla 的 sitemanager.xml")
		}

		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			if collectingFolderName {
				fn := strings.TrimSpace(folderNameBuf.String())
				if fn != "" {
					folderStack = append(folderStack, fn)
				} else {
					folderStack = append(folderStack, "")
				}
				folderNameBuf.Reset()
				collectingFolderName = false
			}

			switch name {
			case "Folder":
				collectingFolderName = true
				folderNameBuf.Reset()
			case "Server":
				inServer = true
				cur = rawFZServer{port: 22}
				currentTag = ""
				currentPassEncoding = ""
			default:
				if inServer {
					currentTag = name
					if name == "Pass" {
						currentPassEncoding = ""
						for _, attr := range t.Attr {
							if strings.EqualFold(attr.Name.Local, "encoding") {
								currentPassEncoding = strings.ToLower(strings.TrimSpace(attr.Value))
							}
						}
					}
				}
			}

		case xml.CharData:
			text := string(t)
			if collectingFolderName {
				folderNameBuf.WriteString(text)
			} else if inServer && currentTag != "" {
				val := strings.TrimSpace(text)
				switch currentTag {
				case "Host":
					cur.hostname += val
				case "Port":
					if p, err := strconv.Atoi(val); err == nil && p > 0 && p <= 65535 {
						cur.port = p
					}
				case "Protocol":
					cur.protocol += val
				case "User":
					cur.username += val
				case "Pass":
					cur.password += text
				case "Name":
					cur.name += text
				case "Comments":
					cur.notes += text
				case "LocalDir":
					cur.localDir += text
				case "RemoteDir":
					cur.remoteDir += text
				}
			}

		case xml.EndElement:
			name := t.Name.Local
			switch name {
			case "Folder":
				if collectingFolderName {
					collectingFolderName = false
					folderNameBuf.Reset()
				} else if len(folderStack) > 0 {
					folderStack = folderStack[:len(folderStack)-1]
				}
			case "Server":
				if inServer {
					cur.hostname = strings.TrimSpace(cur.hostname)
					cur.protocol = strings.TrimSpace(cur.protocol)
					cur.username = strings.TrimSpace(cur.username)
					if cur.username == "" {
						cur.username = "root"
					}
					cur.name = strings.TrimSpace(cur.name)
					if cur.name == "" && cur.hostname != "" {
						cur.name = fmt.Sprintf("%s@%s", cur.username, cur.hostname)
					}
					cur.notes = strings.TrimSpace(cur.notes)
					cur.localDir = strings.TrimSpace(cur.localDir)
					cur.remoteDir = decodeFileZillaRemoteDir(cur.remoteDir)

					// Build group path from non-empty folders.
					nonEmpty := make([]string, 0, len(folderStack))
					for _, f := range folderStack {
						if f != "" {
							nonEmpty = append(nonEmpty, f)
						}
					}
					if len(nonEmpty) > 0 {
						cur.groupName = strings.Join(nonEmpty, " / ")
					} else {
						cur.groupName = "FileZilla"
					}

					results = append(results, cur)
					inServer = false
				}
			case "Pass":
				if inServer && currentTag == "Pass" {
					rawPass := strings.TrimSpace(cur.password)
					switch currentPassEncoding {
					case "base64":
						if rawPass != "" {
							if decoded, err := base64.StdEncoding.DecodeString(rawPass); err == nil {
								cur.password = string(decoded)
							} else {
								cur.password = ""
							}
						}
					case "crypt":
						cur.password = ""
						cur.passwordCrypted = true
					default:
						cur.password = rawPass
					}
					currentTag = ""
				}
			default:
				if inServer && currentTag == name {
					currentTag = ""
				}
			}
		}
	}

	if len(results) == 0 {
		return nil, errors.New("找不到任何 <Server> 站台資料")
	}
	return results, nil
}

// decodeFileZillaRemoteDir converts FileZilla's encoded RemoteDir
// (e.g. "1 0 3 var 3 www 4 html") into a standard POSIX path ("/var/www/html").
func decodeFileZillaRemoteDir(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "/") {
		return s
	}

	// Tokenize header: <serverType> <prefixLen> [<prefix>] <segLen> <segName> ...
	readNum := func(str string) (int, string, bool) {
		str = strings.TrimLeft(str, " ")
		if str == "" {
			return 0, "", false
		}
		sp := strings.IndexByte(str, ' ')
		if sp == -1 {
			n, err := strconv.Atoi(str)
			return n, "", err == nil
		}
		n, err := strconv.Atoi(str[:sp])
		if err != nil {
			return 0, "", false
		}
		return n, str[sp+1:], true
	}

	_, rest, ok := readNum(s) // server type (1 = Unix)
	if !ok {
		return s
	}
	prefixLen, rest, ok := readNum(rest)
	if !ok {
		return s
	}
	if prefixLen > 0 {
		runes := []rune(rest)
		if len(runes) < prefixLen {
			return ""
		}
		rest = strings.TrimLeft(string(runes[prefixLen:]), " ")
	}

	var segments []string
	for strings.TrimSpace(rest) != "" {
		segLen, afterLen, ok := readNum(rest)
		if !ok || segLen < 0 {
			break
		}
		runes := []rune(afterLen)
		if len(runes) < segLen {
			break
		}
		seg := string(runes[:segLen])
		segments = append(segments, seg)
		rest = strings.TrimLeft(string(runes[segLen:]), " ")
	}

	if len(segments) == 0 {
		return "/"
	}
	return "/" + strings.Join(segments, "/")
}
