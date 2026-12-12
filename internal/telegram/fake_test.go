package telegram

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTelegram is a minimal Bot API server: it queues updates for
// getUpdates and records what the bot sends and edits.
type fakeTelegram struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	pending  []update
	nextUp   int64
	nextMsg  int64
	messages map[int64]*fakeMsg // by message id
	order    []int64
	answers  []string // callback answer texts
	docs     []fakeDoc
	files    map[string][]byte
	calls    map[string]int
}

type fakeMsg struct {
	chat  int64
	text  string
	keys  keyboard
	force bool
	reply int64
	edits int
}

type fakeDoc struct {
	chat    int64
	name    string
	data    []byte
	caption string
}

const goodToken = "123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func newFakeTelegram(t *testing.T) *fakeTelegram {
	f := &fakeTelegram{t: t, messages: map[int64]*fakeMsg{}, files: map[string][]byte{}, calls: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTelegram) serve(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/file/bot"+goodToken+"/") {
		f.mu.Lock()
		data, ok := f.files[strings.TrimPrefix(r.URL.Path, "/file/bot"+goodToken+"/")]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
		return
	}
	token, method, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/bot"), "/")
	if token != goodToken {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
		return
	}
	var p map[string]any
	var doc *fakeDoc
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		_ = r.ParseMultipartForm(32 << 20)
		file, hdr, err := r.FormFile("document")
		if err == nil {
			data, _ := io.ReadAll(file)
			var chat int64
			_, _ = fmt.Sscan(r.FormValue("chat_id"), &chat)
			doc = &fakeDoc{chat: chat, name: hdr.Filename, data: data, caption: r.FormValue("caption")}
		}
	} else {
		_ = json.NewDecoder(r.Body).Decode(&p)
	}
	f.mu.Lock()
	f.calls[method]++
	f.mu.Unlock()

	ok := func(v any) {
		b, _ := json.Marshal(map[string]any{"ok": true, "result": v})
		_, _ = w.Write(b)
	}
	switch method {
	case "getMe":
		ok(map[string]any{"id": 1, "is_bot": true, "first_name": "SSHCab", "username": "sshcab_test_bot"})
	case "getUpdates":
		deadline := time.Now().Add(300 * time.Millisecond)
		for {
			f.mu.Lock()
			ups := f.pending
			f.pending = nil
			f.mu.Unlock()
			if len(ups) > 0 || time.Now().After(deadline) {
				ok(ups)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	case "sendMessage":
		f.mu.Lock()
		f.nextMsg++
		id := f.nextMsg
		m := &fakeMsg{chat: int64(p["chat_id"].(float64)), text: p["text"].(string)}
		m.keys, m.force = parseMarkup(p["reply_markup"])
		if rp, ok := p["reply_parameters"].(map[string]any); ok {
			m.reply = int64(rp["message_id"].(float64))
		}
		f.messages[id] = m
		f.order = append(f.order, id)
		f.mu.Unlock()
		ok(map[string]any{"message_id": id, "chat": map[string]any{"id": m.chat, "type": "private"}})
	case "editMessageText":
		f.mu.Lock()
		m := f.messages[int64(p["message_id"].(float64))]
		if m == nil {
			f.mu.Unlock()
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`)
			return
		}
		m.text = p["text"].(string)
		m.keys, _ = parseMarkup(p["reply_markup"])
		m.edits++
		f.mu.Unlock()
		ok(true)
	case "answerCallbackQuery":
		f.mu.Lock()
		text, _ := p["text"].(string)
		f.answers = append(f.answers, text)
		f.mu.Unlock()
		ok(true)
	case "sendDocument":
		f.mu.Lock()
		if doc != nil {
			f.docs = append(f.docs, *doc)
		}
		f.mu.Unlock()
		ok(map[string]any{"message_id": 0})
	case "getFile":
		ok(map[string]any{"file_id": p["file_id"], "file_path": "documents/" + p["file_id"].(string)})
	default: // deleteWebhook, setMyCommands, sendChatAction
		ok(true)
	}
}

func parseMarkup(v any) (keyboard, bool) {
	if v == nil {
		return nil, false
	}
	b, _ := json.Marshal(v)
	var m struct {
		Inline keyboard `json:"inline_keyboard"`
		Force  bool     `json:"force_reply"`
	}
	_ = json.Unmarshal(b, &m)
	return m.Inline, m.Force
}

func (f *fakeTelegram) push(u update) {
	f.mu.Lock()
	f.nextUp++
	u.UpdateID = f.nextUp
	f.pending = append(f.pending, u)
	f.mu.Unlock()
}

// say sends a text message from a user in their private chat.
func (f *fakeTelegram) say(uid int64, text string) {
	f.push(update{Message: &message{From: &user{ID: uid, FirstName: "Ann", Username: "ann"}, Chat: chatInfo{ID: uid, Type: "private"}, Text: text}})
}

func (f *fakeTelegram) sendFile(uid int64, name string, data []byte, caption string) {
	f.mu.Lock()
	id := fmt.Sprintf("file%d", len(f.files)+1)
	f.files["documents/"+id] = data
	f.mu.Unlock()
	f.push(update{Message: &message{From: &user{ID: uid}, Chat: chatInfo{ID: uid, Type: "private"}, Caption: caption,
		Document: &document{FileID: id, FileName: name, FileSize: int64(len(data))}}})
}

// press taps the first button whose text contains label on the newest
// message (of uid) that has such a button.
func (f *fakeTelegram) press(uid int64, label string) {
	f.t.Helper()
	var msgID int64
	var data string
	waitUntil(f.t, "button "+label, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		for i := len(f.order) - 1; i >= 0; i-- {
			m := f.messages[f.order[i]]
			if m.chat != uid {
				continue
			}
			for _, row := range m.keys {
				for _, b := range row {
					if strings.Contains(b.Text, label) && b.Data != "" {
						msgID, data = f.order[i], b.Data
						return true
					}
				}
			}
		}
		return false
	})
	f.push(update{Callback: &callbackQuery{ID: fmt.Sprint(time.Now().UnixNano()), From: user{ID: uid},
		Message: &message{MessageID: msgID, Chat: chatInfo{ID: uid, Type: "private"}}, Data: data}})
}

// waitText waits until some message to uid contains all parts and returns
// its id.
func (f *fakeTelegram) waitText(uid int64, parts ...string) int64 {
	f.t.Helper()
	var id int64
	waitUntil(f.t, fmt.Sprintf("message with %q", parts), func() bool {
		id = f.find(uid, parts...)
		return id != 0
	})
	return id
}

func (f *fakeTelegram) find(uid int64, parts ...string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.order) - 1; i >= 0; i-- {
		m := f.messages[f.order[i]]
		if m.chat != uid {
			continue
		}
		all := true
		for _, p := range parts {
			all = all && strings.Contains(m.text, p)
		}
		if all {
			return f.order[i]
		}
	}
	return 0
}

func (f *fakeTelegram) msg(id int64) fakeMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.messages[id]
}

func (f *fakeTelegram) count(uid int64) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, m := range f.messages {
		if m.chat == uid {
			n++
		}
	}
	return n
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
