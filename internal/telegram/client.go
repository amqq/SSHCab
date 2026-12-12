package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultAPI is the Telegram Bot API server.
const DefaultAPI = "https://api.telegram.org"

// maxDownload is the largest file the Bot API lets bots download.
const maxDownload = 20 << 20

// client calls the Telegram Bot API. Only the methods the bot needs are
// implemented.
type client struct {
	base  string // https://api.telegram.org/bot<token>
	files string // https://api.telegram.org/file/bot<token>
	http  *http.Client
}

func newClient(api, token string) *client {
	api = strings.TrimRight(api, "/")
	return &client{base: api + "/bot" + token, files: api + "/file/bot" + token, http: &http.Client{Timeout: 70 * time.Second}}
}

// apiError is an error answer from Telegram.
type apiError struct {
	Code       int
	Desc       string
	RetryAfter int // seconds, for 429
}

func (e *apiError) Error() string { return fmt.Sprintf("telegram: %d %s", e.Code, e.Desc) }

func isAPIError(err error, code int, desc string) bool {
	var ae *apiError
	return errors.As(err, &ae) && (code == 0 || ae.Code == code) && strings.Contains(strings.ToLower(ae.Desc), desc)
}

type envelope struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// call posts params as JSON and decodes the result into out (may be nil).
// A 429 answer is retried once after the delay Telegram asks for.
func (c *client) call(ctx context.Context, method string, params, out any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/"+method, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		err = c.do(req, out)
		var ae *apiError
		if attempt == 0 && errors.As(err, &ae) && ae.Code == http.StatusTooManyRequests && ae.RetryAfter > 0 && ae.RetryAfter <= 30 {
			select {
			case <-time.After(time.Duration(ae.RetryAfter) * time.Second):
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return err
	}
}

// transportErr drops the request URL from a transport error: it contains
// the bot token, and these errors reach the log, the panel and chats.
func transportErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("telegram request failed: %w", ue.Err)
	}
	return err
}

func (c *client) do(req *http.Request, out any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		return transportErr(err)
	}
	defer resp.Body.Close()
	var env envelope
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&env); err != nil {
		return fmt.Errorf("telegram: %s: unreadable answer (HTTP %d)", req.URL.Path[strings.LastIndexByte(req.URL.Path, '/')+1:], resp.StatusCode)
	}
	if !env.OK {
		return &apiError{Code: env.ErrorCode, Desc: env.Description, RetryAfter: env.Parameters.RetryAfter}
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

// ---- types ----

type user struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

type chatInfo struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // private | group | supergroup | channel
}

type document struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	FileSize int64  `json:"file_size"`
}

type message struct {
	MessageID int64     `json:"message_id"`
	From      *user     `json:"from"`
	Chat      chatInfo  `json:"chat"`
	Text      string    `json:"text"`
	Caption   string    `json:"caption"`
	Document  *document `json:"document"`
}

type callbackQuery struct {
	ID      string   `json:"id"`
	From    user     `json:"from"`
	Message *message `json:"message"`
	Data    string   `json:"data"`
}

type update struct {
	UpdateID int64          `json:"update_id"`
	Message  *message       `json:"message"`
	Callback *callbackQuery `json:"callback_query"`
}

// button is an inline keyboard button: a callback or a URL.
type button struct {
	Text  string `json:"text"`
	Data  string `json:"callback_data,omitempty"`
	URL   string `json:"url,omitempty"`
	Style string `json:"style,omitempty"` // danger | success | primary
}

type keyboard [][]button

type markup struct {
	Inline keyboard `json:"inline_keyboard"`
}

type forceReply struct {
	ForceReply  bool   `json:"force_reply"`
	Placeholder string `json:"input_field_placeholder,omitempty"`
}

// ---- methods ----

func (c *client) getMe(ctx context.Context) (user, error) {
	var u user
	err := c.call(ctx, "getMe", struct{}{}, &u)
	return u, err
}

func (c *client) deleteWebhook(ctx context.Context) error {
	return c.call(ctx, "deleteWebhook", map[string]any{"drop_pending_updates": false}, nil)
}

func (c *client) getUpdates(ctx context.Context, offset int64, timeout int) ([]update, error) {
	var ups []update
	err := c.call(ctx, "getUpdates", map[string]any{
		"offset": offset, "timeout": timeout, "allowed_updates": []string{"message", "callback_query"},
	}, &ups)
	return ups, err
}

type command struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

func (c *client) setMyCommands(ctx context.Context, cmds []command) error {
	return c.call(ctx, "setMyCommands", map[string]any{"commands": cmds}, nil)
}

// outMessage is a message to send or an edit to make.
type outMessage struct {
	Text    string
	Keys    keyboard
	Force   *forceReply // ask for a reply instead of showing buttons
	ReplyTo int64
	Silent  bool
}

func (m outMessage) params(chatID int64) map[string]any {
	p := map[string]any{
		"chat_id":              chatID,
		"text":                 m.Text,
		"parse_mode":           "HTML",
		"link_preview_options": map[string]bool{"is_disabled": true},
	}
	switch {
	case m.Force != nil:
		p["reply_markup"] = m.Force
	case m.Keys != nil:
		p["reply_markup"] = markup{Inline: m.Keys}
	}
	if m.ReplyTo != 0 {
		p["reply_parameters"] = map[string]any{"message_id": m.ReplyTo, "allow_sending_without_reply": true}
	}
	if m.Silent {
		p["disable_notification"] = true
	}
	return p
}

func (c *client) send(ctx context.Context, chatID int64, m outMessage) (int64, error) {
	var res message
	err := c.call(ctx, "sendMessage", m.params(chatID), &res)
	if err != nil && hasURLButton(m.Keys) && isAPIError(err, http.StatusBadRequest, "button_url") {
		// Telegram rejects some panel URLs (localhost, IPs): send without them.
		m.Keys = withoutURLButtons(m.Keys)
		err = c.call(ctx, "sendMessage", m.params(chatID), &res)
	}
	return res.MessageID, err
}

// edit replaces a message's text and buttons. An unchanged message is not
// an error.
func (c *client) edit(ctx context.Context, chatID, msgID int64, m outMessage) error {
	p := m.params(chatID)
	p["message_id"] = msgID
	delete(p, "reply_parameters")
	delete(p, "disable_notification")
	if m.Keys == nil {
		p["reply_markup"] = markup{Inline: keyboard{}}
	}
	err := c.call(ctx, "editMessageText", p, nil)
	if err != nil && hasURLButton(m.Keys) && isAPIError(err, http.StatusBadRequest, "button_url") {
		p["reply_markup"] = markup{Inline: withoutURLButtons(m.Keys)}
		err = c.call(ctx, "editMessageText", p, nil)
	}
	if isAPIError(err, http.StatusBadRequest, "message is not modified") {
		return nil
	}
	return err
}

func (c *client) answer(ctx context.Context, callbackID, text string, alert bool) error {
	p := map[string]any{"callback_query_id": callbackID}
	if text != "" {
		p["text"] = text
		p["show_alert"] = alert
	}
	return c.call(ctx, "answerCallbackQuery", p, nil)
}

func (c *client) typing(ctx context.Context, chatID int64, action string) {
	_ = c.call(ctx, "sendChatAction", map[string]any{"chat_id": chatID, "action": action}, nil)
}

// sendDocument uploads data as a file.
func (c *client) sendDocument(ctx context.Context, chatID int64, name string, data []byte, caption string, keys keyboard) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("chat_id", fmt.Sprint(chatID))
	if caption != "" {
		_ = w.WriteField("caption", caption)
		_ = w.WriteField("parse_mode", "HTML")
	}
	if keys != nil {
		b, _ := json.Marshal(markup{Inline: withoutURLButtons(keys)})
		_ = w.WriteField("reply_markup", string(b))
	}
	fw, err := w.CreateFormFile("document", name)
	if err != nil {
		return err
	}
	_, _ = fw.Write(data)
	if err := w.Close(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/sendDocument", &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	return c.do(req, nil)
}

// download opens a file the user sent. The caller closes the reader.
func (c *client) download(ctx context.Context, fileID string) (io.ReadCloser, error) {
	var f struct {
		FilePath string `json:"file_path"`
		FileSize int64  `json:"file_size"`
	}
	if err := c.call(ctx, "getFile", map[string]any{"file_id": fileID}, &f); err != nil {
		if isAPIError(err, http.StatusBadRequest, "too big") {
			return nil, errors.New("the file is larger than 20 MB, the most a bot can download; upload it in the panel")
		}
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.files+"/"+f.FilePath, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, transportErr(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("download failed (HTTP %d)", resp.StatusCode)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, maxDownload+1), resp.Body}, nil
}

func hasURLButton(k keyboard) bool {
	for _, row := range k {
		for _, b := range row {
			if b.URL != "" {
				return true
			}
		}
	}
	return false
}

func withoutURLButtons(k keyboard) keyboard {
	if k == nil {
		return nil
	}
	out := keyboard{}
	for _, row := range k {
		var r []button
		for _, b := range row {
			if b.URL == "" {
				r = append(r, b)
			}
		}
		if len(r) > 0 {
			out = append(out, r)
		}
	}
	return out
}
