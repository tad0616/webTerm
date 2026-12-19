package api

import (
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
	"webterm/internal/auth"
	"webterm/internal/crypto"
)

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	if !crypto.CheckPassword(u.PasswordHash, body.CurrentPassword) {
		writeError(w, http.StatusUnauthorized, "目前密碼不正確")
		return
	}
	if len(body.NewPassword) < 8 {
		writeError(w, http.StatusBadRequest, "新密碼長度至少需要 8 個字元")
		return
	}

	newHash, err := crypto.HashPassword(body.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密碼雜湊失敗")
		return
	}
	if err := s.store.UpdateUserPassword(u.ID, newHash); err != nil {
		writeError(w, http.StatusInternalServerError, "更新密碼失敗")
		return
	}

	// Revoke all other active sessions for security.
	if cookie, err := r.Cookie(auth.SessionCookieName); err == nil && cookie.Value != "" {
		_ = s.store.DeleteOtherSessions(u.ID, cookie.Value)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "密碼已更新，其他裝置已自動登出",
	})
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())

	secret, err := crypto.GenerateTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "產生 2FA 金鑰失敗")
		return
	}
	uri := crypto.BuildTOTPURI("WebTerm", u.Username, secret)
	pngBytes, err := qrcode.Encode(uri, qrcode.Medium, 220)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "產生 QR Code 失敗")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"secret":      secret,
		"otpauth_uri": uri,
		"qr_data_url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
	})
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var body struct {
		Secret string `json:"secret"`
		Code   string `json:"code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	secret := strings.ToUpper(strings.TrimSpace(body.Secret))
	if len(secret) < 16 {
		writeError(w, http.StatusBadRequest, "無效的 2FA 金鑰")
		return
	}
	if !crypto.VerifyTOTP(secret, body.Code, time.Now()) {
		writeError(w, http.StatusBadRequest, "6 位數驗證碼不正確或已過期，請重新輸入")
		return
	}

	secretEnc, err := crypto.EncryptString(s.cfg.MasterKey, secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "加密 2FA 金鑰失敗")
		return
	}
	if err := s.store.SetUserTOTP(u.ID, secretEnc, true); err != nil {
		writeError(w, http.StatusInternalServerError, "啟用 2FA 失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"totp_enabled": true,
		"message":      "已成功啟用兩步驟驗證 (2FA)",
	})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var body struct {
		CurrentPassword string `json:"current_password"`
		Code            string `json:"code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	if !crypto.CheckPassword(u.PasswordHash, body.CurrentPassword) {
		writeError(w, http.StatusUnauthorized, "目前密碼不正確")
		return
	}
	if u.TOTPEnabled {
		secret, err := crypto.DecryptString(s.cfg.MasterKey, u.TOTPSecretEnc)
		if err != nil || !crypto.VerifyTOTP(secret, body.Code, time.Now()) {
			writeError(w, http.StatusBadRequest, "6 位數驗證碼不正確")
			return
		}
	}

	if err := s.store.SetUserTOTP(u.ID, "", false); err != nil {
		writeError(w, http.StatusInternalServerError, "停用 2FA 失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"totp_enabled": false,
		"message":      "已停用兩步驟驗證 (2FA)",
	})
}

func (s *Server) handleListLoginLogs(w http.ResponseWriter, r *http.Request) {
	logs, err := s.store.ListLoginLogs(30)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取登入紀錄失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}
