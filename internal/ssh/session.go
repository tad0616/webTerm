package ssh

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	gossh "golang.org/x/crypto/ssh"
)

type clientMessage struct {
	Type string `json:"type"` // "input" | "resize" | "ping"
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

type serverMessage struct {
	Type    string `json:"type"` // "status" | "error" | "closed"
	Status  string `json:"status,omitempty"`
	Message string `json:"message,omitempty"`
}

type safeWS struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (s *safeWS) writeJSON(msg serverMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return s.conn.WriteJSON(msg)
}

func (s *safeWS) writeBinary(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return s.conn.WriteMessage(websocket.BinaryMessage, data)
}

func (s *safeWS) writePing() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return s.conn.WriteMessage(websocket.PingMessage, nil)
}

// ServeTerminal bridges a WebSocket connection with an interactive SSH PTY session.
func ServeTerminal(wsConn *websocket.Conn, params ConnectParams, initCols, initRows int) {
	ws := &safeWS{conn: wsConn}
	defer wsConn.Close()

	if initCols <= 0 {
		initCols = 100
	}
	if initRows <= 0 {
		initRows = 30
	}

	_ = ws.writeJSON(serverMessage{Type: "status", Status: "connecting"})

	bundle, err := Dial(params)
	if err != nil {
		_ = ws.writeJSON(serverMessage{Type: "error", Message: err.Error()})
		return
	}
	defer bundle.Close()
	client := bundle.Client

	session, err := client.NewSession()
	if err != nil {
		_ = ws.writeJSON(serverMessage{Type: "error", Message: fmt.Sprintf("建立 SSH Session 失敗: %v", err)})
		return
	}
	defer session.Close()

	modes := gossh.TerminalModes{
		gossh.ECHO:          1,
		gossh.TTY_OP_ISPEED: 14400,
		gossh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty("xterm-256color", initRows, initCols, modes); err != nil {
		_ = ws.writeJSON(serverMessage{Type: "error", Message: fmt.Sprintf("請求 PTY 失敗: %v", err)})
		return
	}

	stdin, err := session.StdinPipe()
	if err != nil {
		_ = ws.writeJSON(serverMessage{Type: "error", Message: fmt.Sprintf("取得 Stdin 失敗: %v", err)})
		return
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = ws.writeJSON(serverMessage{Type: "error", Message: fmt.Sprintf("取得 Stdout 失敗: %v", err)})
		return
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		_ = ws.writeJSON(serverMessage{Type: "error", Message: fmt.Sprintf("取得 Stderr 失敗: %v", err)})
		return
	}

	if err := session.Shell(); err != nil {
		_ = ws.writeJSON(serverMessage{Type: "error", Message: fmt.Sprintf("啟動 Shell 失敗: %v", err)})
		return
	}

	_ = ws.writeJSON(serverMessage{Type: "status", Status: "connected"})

	done := make(chan struct{})
	var closeOnce sync.Once
	closeDone := func() {
		closeOnce.Do(func() {
			close(done)
			_ = session.Close()
			_ = bundle.Close()
		})
	}

	// Keepalive loop for both SSH and WebSocket.
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
				if err != nil {
					closeDone()
					return
				}
				if err := ws.writePing(); err != nil {
					closeDone()
					return
				}
			}
		}
	}()

	// Stream stdout & stderr to WebSocket as binary frames.
	streamOut := func(r io.Reader) {
		buf := make([]byte, 8192)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				if wErr := ws.writeBinary(chunk); wErr != nil {
					closeDone()
					return
				}
			}
			if err != nil {
				return
			}
		}
	}

	var outWG sync.WaitGroup
	outWG.Add(2)
	go func() {
		defer outWG.Done()
		streamOut(stdout)
	}()
	go func() {
		defer outWG.Done()
		streamOut(stderr)
	}()

	// Notify client when remote shell exits.
	go func() {
		err := session.Wait()
		outWG.Wait()
		msg := "連線已結束"
		if err != nil {
			msg = fmt.Sprintf("連線已結束 (%v)", err)
		}
		_ = ws.writeJSON(serverMessage{Type: "closed", Message: msg})
		closeDone()
	}()

	// Read WebSocket messages from browser.
	wsConn.SetReadLimit(1 << 20)
	for {
		msgType, payload, err := wsConn.ReadMessage()
		if err != nil {
			closeDone()
			return
		}
		if msgType == websocket.BinaryMessage {
			if _, err := stdin.Write(payload); err != nil {
				closeDone()
				return
			}
			continue
		}
		if msgType != websocket.TextMessage {
			continue
		}
		var cm clientMessage
		if err := json.Unmarshal(payload, &cm); err != nil {
			continue
		}
		switch cm.Type {
		case "input":
			if cm.Data != "" {
				if _, err := io.WriteString(stdin, cm.Data); err != nil {
					closeDone()
					return
				}
			}
		case "resize":
			if cm.Cols > 0 && cm.Rows > 0 {
				_ = session.WindowChange(cm.Rows, cm.Cols)
			}
		case "ping":
			// client-side heartbeat
		}
	}
}
