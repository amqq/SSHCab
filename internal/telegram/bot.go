// Package telegram is SSHCab's Telegram bot: run scripts, templates,
// commands and file uploads, follow and cancel processes, manage servers,
// and receive notifications, all from a private chat.
//
// The bot is an adapter over the same services the HTTP API uses (process
// engine, servers, scripts, templates, files), so validation, limits and
// history are identical to the panel. It uses long polling: SSHCab only
// connects out to Telegram and needs no public address.
//
// Only Telegram users listed in Settings may use it, and only in private
// chats. Anything that runs, deletes or changes something asks for a
// confirmation first.
package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/amqq/SSHCab/internal/files"
	"github.com/amqq/SSHCab/internal/hostmetrics"
	"github.com/amqq/SSHCab/internal/process"
	"github.com/amqq/SSHCab/internal/scripts"
	"github.com/amqq/SSHCab/internal/servers"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/templates"
)

// Deps are the services the bot uses.
type Deps struct {
	Store     store.Store
	Engine    *process.Engine
	Servers   *servers.Service
	Scripts   *scripts.Service
	Templates *templates.Service
	Files     *files.Service
	Settings  *settings.Service
	SSH       *sshx.Manager
	Metrics   *hostmetrics.Sampler
	Log       *slog.Logger
	Version   string

	// API is the Bot API server (tests use a fake one). Empty means
	// DefaultAPI.
	API string
	// SettingsPoll is how often a changed bot token is noticed (2s).
	SettingsPoll time.Duration
	// ProgressEvery is how often live process messages update (3s).
	ProgressEvery time.Duration
}

// Status is shown in the panel's Settings page.
type Status struct {
	Configured bool   `json:"configured"`
	Running    bool   `json:"running"`
	Username   string `json:"username,omitempty"`
	Error      string `json:"error,omitempty"`
	Users      int    `json:"users"`
}

const (
	maxGens        = 10000            // screen generations kept (see show)
	pollTimeout    = 25 * time.Second // getUpdates long poll
	confirmTTL     = 2 * time.Minute
	wizardTTL      = 30 * time.Minute
	strangerReply  = 10 * time.Minute // how often an unknown user is told their ID
	notesQueue     = 256
	maxWatchedTime = 24 * time.Hour
)

// Bot is the Telegram bot. The zero value is not usable; use New. All
// exported methods are safe on a nil *Bot (the API calls them without
// checking whether a bot exists).
type Bot struct {
	d Deps

	mu        sync.Mutex
	status    Status
	cl        *client
	ctx       context.Context // of the running poll loop
	chats     map[int64]*chat
	live      map[watch]liveWatch // message -> process it follows
	watchSeq  uint64              // identifies watcher goroutines
	gens      map[watch]int       // message -> screen generation (see show)
	queues    map[int64]chan update
	strangers map[int64]time.Time

	notes chan note
}

// watch is a message that shows a running process.
type watch struct {
	chatID, msgID int64
}

// New creates the bot. Run starts it.
func New(d Deps) *Bot {
	if d.API == "" {
		d.API = DefaultAPI
	}
	if d.SettingsPoll <= 0 {
		d.SettingsPoll = 2 * time.Second
	}
	if d.ProgressEvery <= 0 {
		d.ProgressEvery = 3 * time.Second
	}
	return &Bot{d: d, chats: map[int64]*chat{}, live: map[watch]liveWatch{}, gens: map[watch]int{}, queues: map[int64]chan update{}, strangers: map[int64]time.Time{},
		notes: make(chan note, notesQueue)}
}

// Status reports whether the bot is connected.
func (b *Bot) Status() Status {
	if b == nil {
		return Status{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.status
	cur := b.d.Settings.Get()
	s.Configured = cur.TelegramBotToken != ""
	s.Users = len(cur.TelegramUsers())
	return s
}

func (b *Bot) setStatus(s Status) {
	b.mu.Lock()
	b.status = s
	b.mu.Unlock()
}

// Run polls Telegram until ctx ends. It follows changes of the bot token in
// Settings without a restart.
func (b *Bot) Run(ctx context.Context) {
	go b.sendNotes(ctx)
	for ctx.Err() == nil {
		token := b.d.Settings.Get().TelegramBotToken
		if token == "" {
			b.setStatus(Status{})
			b.waitTokenChange(ctx, token, 0)
			continue
		}
		b.setStatus(Status{}) // connecting; clears the previous bot's name or error
		runCtx, cancel := context.WithCancel(ctx)
		go func() {
			b.waitTokenChange(runCtx, token, 0)
			cancel()
		}()
		err := b.serve(runCtx, token)
		cancel()
		b.mu.Lock()
		b.cl, b.ctx = nil, nil
		b.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			b.setStatus(Status{Error: err.Error()})
			b.d.Log.Warn("telegram bot stopped", "error", err)
			b.waitTokenChange(ctx, token, 30*time.Second) // retry later or with a new token
		}
	}
}

// waitTokenChange returns when the token differs from token, ctx ends, or
// limit (if > 0) passes.
func (b *Bot) waitTokenChange(ctx context.Context, token string, limit time.Duration) {
	t := time.NewTicker(b.d.SettingsPoll)
	defer t.Stop()
	var deadline <-chan time.Time
	if limit > 0 {
		deadline = time.After(limit)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline:
			return
		case <-t.C:
			if b.d.Settings.Get().TelegramBotToken != token {
				return
			}
		}
	}
}

func (b *Bot) serve(ctx context.Context, token string) error {
	cl := newClient(b.d.API, token)
	me, err := cl.getMe(ctx)
	if err != nil {
		if isAPIError(err, http.StatusUnauthorized, "") || isAPIError(err, http.StatusNotFound, "") {
			return errors.New("Telegram rejected the bot token; copy it again from @BotFather") //nolint:staticcheck // shown in the panel
		}
		return fmt.Errorf("cannot reach Telegram: %w", err)
	}
	// Polling does not work while a webhook is set.
	if err := cl.deleteWebhook(ctx); err != nil {
		return fmt.Errorf("cannot reach Telegram: %w", err)
	}
	if err := cl.setMyCommands(ctx, botCommands); err != nil {
		b.d.Log.Warn("telegram: set bot commands", "error", err)
	}
	b.mu.Lock()
	b.cl, b.ctx = cl, ctx
	b.status = Status{Running: true, Username: me.Username}
	b.mu.Unlock()
	b.d.Log.Info("telegram bot connected", "bot", me.Username)

	var offset int64
	failures := 0
	for {
		ups, err := cl.getUpdates(ctx, offset, int(pollTimeout.Seconds()))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if isAPIError(err, http.StatusConflict, "") {
				return errors.New("another program is using this bot token (only one can poll for updates); stop it or create a new bot") //nolint:staticcheck // shown in the panel
			}
			if isAPIError(err, http.StatusUnauthorized, "") {
				return errors.New("Telegram rejected the bot token; copy it again from @BotFather") //nolint:staticcheck // shown in the panel
			}
			failures++
			b.mu.Lock()
			b.status.Error = "connection problem: " + err.Error()
			b.mu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(min(failures, 10)) * 3 * time.Second):
			}
			continue
		}
		if failures > 0 {
			failures = 0
			b.mu.Lock()
			b.status.Error = ""
			b.mu.Unlock()
		}
		for _, u := range ups {
			offset = max(offset, u.UpdateID+1)
			b.dispatch(ctx, cl, u)
		}
	}
}

// ---- access ----

func (b *Bot) allowed(id int64) bool {
	return slices.Contains(b.d.Settings.Get().TelegramUsers(), id)
}

// stranger answers a user who is not allowed (at most every few minutes),
// telling them their ID so an admin can add it.
func (b *Bot) stranger(ctx context.Context, cl *client, u user, chatID int64, private bool) {
	b.mu.Lock()
	last, seen := b.strangers[u.ID]
	recent := seen && time.Since(last) < strangerReply
	if !recent {
		// Entries older than strangerReply are no longer needed.
		for id, t := range b.strangers {
			if time.Since(t) >= strangerReply {
				delete(b.strangers, id)
			}
		}
		b.strangers[u.ID] = time.Now()
	}
	b.mu.Unlock()
	if recent {
		return
	}
	b.d.Log.Warn("telegram: message from a user who is not allowed", "user_id", u.ID, "username", u.Username)
	if !private {
		return
	}
	_, _ = cl.send(ctx, chatID, outMessage{Text: "🔒 <b>This bot is private.</b>\n\n" +
		"Your Telegram user ID is " + code(fmt.Sprint(u.ID)) + ".\n" +
		"To use the bot, an SSHCab admin adds this ID in <b>Settings → Telegram → Allowed users</b>."})
}

// ---- updates ----

// dispatch handles updates of one chat in order, and different chats in
// parallel.
func (b *Bot) dispatch(ctx context.Context, cl *client, u update) {
	var chatID int64
	switch {
	case u.Callback != nil && u.Callback.Message != nil:
		chatID = u.Callback.Message.Chat.ID
	case u.Message != nil:
		chatID = u.Message.Chat.ID
	default:
		go b.handle(ctx, cl, u)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.queues[chatID]
	if q == nil {
		q = make(chan update, 64)
		b.queues[chatID] = q
		go b.worker(ctx, cl, chatID, q)
	}
	select {
	case q <- u:
	default:
		b.d.Log.Warn("telegram: too many updates for one chat; update dropped", "chat", chatID)
	}
}

func (b *Bot) worker(ctx context.Context, cl *client, chatID int64, q chan update) {
	idle := time.NewTimer(time.Minute)
	defer idle.Stop()
	for {
		select {
		case <-ctx.Done():
			b.mu.Lock()
			if b.queues[chatID] == q { // a newer connection may own the chat now
				delete(b.queues, chatID)
			}
			b.mu.Unlock()
			return
		case u := <-q:
			b.handle(ctx, cl, u)
			idle.Reset(time.Minute)
		case <-idle.C:
			b.mu.Lock()
			if len(q) == 0 {
				if b.queues[chatID] == q {
					delete(b.queues, chatID)
				}
				b.mu.Unlock()
				return
			}
			b.mu.Unlock()
			idle.Reset(time.Minute)
		}
	}
}

func (b *Bot) handle(ctx context.Context, cl *client, u update) {
	defer func() {
		if r := recover(); r != nil {
			b.d.Log.Error("telegram: handler panic", "panic", r)
		}
	}()
	switch {
	case u.Callback != nil:
		cq := u.Callback
		if cq.Message == nil {
			_ = cl.answer(ctx, cq.ID, "", false)
			return
		}
		if cq.Message.Chat.Type != "private" || !b.allowed(cq.From.ID) {
			_ = cl.answer(ctx, cq.ID, "You are not allowed to use this bot.", true)
			return
		}
		c := b.chat(cq.Message.Chat.ID)
		c.mu.Lock()
		defer c.mu.Unlock()
		r := &req{b: b, cl: cl, ctx: ctx, c: c, user: cq.From, msgID: cq.Message.MessageID, cbID: cq.ID}
		defer r.finish() // the button stops spinning even if a handler fails
		b.onCallback(r, cq.Data)
	case u.Message != nil:
		m := u.Message
		if m.From == nil || m.From.IsBot {
			return
		}
		private := m.Chat.Type == "private"
		if !private || !b.allowed(m.From.ID) {
			b.stranger(ctx, cl, *m.From, m.Chat.ID, private)
			return
		}
		c := b.chat(m.Chat.ID)
		c.mu.Lock()
		defer c.mu.Unlock()
		r := &req{b: b, cl: cl, ctx: ctx, c: c, user: *m.From}
		b.onMessage(r, m)
	}
}

func (b *Bot) chat(id int64) *chat {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.chats[id]
	if c == nil {
		c = &chat{id: id, confirms: map[string]*confirm{}}
		b.chats[id] = c
	}
	return c
}

// audit writes a bot action to the application log.
func (r *req) audit(action string, attrs ...any) {
	r.b.d.Log.Info("telegram action", append([]any{"action", action, "user_id", r.user.ID, "username", r.user.Username}, attrs...)...)
}

// ---- requests ----

// chat is the state of one private chat. Its mutex serialises updates.
type chat struct {
	mu       sync.Mutex
	id       int64
	wiz      *wizard
	ask      *prompt
	confirms map[string]*confirm
	nextID   int
}

// prompt is text the bot is waiting for.
type prompt struct {
	kind  string // commands | dest
	wizID int
}

// confirm is an action waiting for its confirmation button.
type confirm struct {
	expires time.Time
	run     func(r *req)
}

// req is one update being handled.
type req struct {
	b     *Bot
	cl    *client
	ctx   context.Context
	c     *chat
	user  user
	msgID int64  // message of the pressed button (0 for typed messages)
	cbID  string // callback query to answer
	toast string
	alert bool
	done  bool
}

// show puts a screen on the button's message, or sends it as a new message
// for typed commands. It returns the message id.
func (r *req) show(m outMessage) int64 {
	if r.msgID != 0 {
		// The message shows something new: a live process view on it ends,
		// and background work started for the old screen must not edit it.
		w := watch{chatID: r.c.id, msgID: r.msgID}
		r.b.mu.Lock()
		delete(r.b.live, w)
		if len(r.b.gens) > maxGens {
			// Bound the map. Pending background work for older screens then
			// sees a different generation and does not edit its message.
			clear(r.b.gens)
		}
		r.b.gens[w]++
		r.b.mu.Unlock()
		if err := r.cl.edit(r.ctx, r.c.id, r.msgID, m); err != nil {
			r.b.d.Log.Warn("telegram: edit message", "error", err)
		}
		return r.msgID
	}
	return r.send(m)
}

// later runs slow work without blocking the chat, then shows its result
// on the button's message unless that message shows another screen by
// then.
func (r *req) later(work func() outMessage) {
	w := watch{chatID: r.c.id, msgID: r.msgID}
	r.b.mu.Lock()
	gen := r.b.gens[w]
	r.b.mu.Unlock()
	c, cl, ctx := r.c, r.cl, r.ctx
	go func() {
		m := work()
		c.mu.Lock()
		defer c.mu.Unlock()
		r.b.mu.Lock()
		same := r.b.gens[w] == gen
		r.b.mu.Unlock()
		if same {
			_ = cl.edit(ctx, w.chatID, w.msgID, m)
		}
	}()
}

// send always sends a new message.
func (r *req) send(m outMessage) int64 {
	id, err := r.cl.send(r.ctx, r.c.id, m)
	if err != nil {
		r.b.d.Log.Warn("telegram: send message", "error", err)
	}
	return id
}

// say shows a short notice on the button press (or sends it as a message).
func (r *req) say(text string, alert bool) {
	if r.cbID != "" {
		r.toast, r.alert = text, alert
		return
	}
	r.send(outMessage{Text: esc(text)})
}

func (r *req) finish() {
	if r.cbID != "" && !r.done {
		r.done = true
		_ = r.cl.answer(r.ctx, r.cbID, r.toast, r.alert)
	}
}

// answerNow answers the button press before slow work.
func (r *req) answerNow(text string) {
	r.toast = text
	r.finish()
}

// ask waits for confirmation of a risky action. The screen shows text and
// two buttons; run is called when the first is pressed within confirmTTL.
func (r *req) askConfirm(text, yes string, run func(r *req)) {
	r.c.nextID++
	tok := fmt.Sprintf("%x", r.c.nextID)
	for k, cf := range r.c.confirms {
		if time.Now().After(cf.expires) {
			delete(r.c.confirms, k)
		}
	}
	r.c.confirms[tok] = &confirm{expires: time.Now().Add(confirmTTL), run: run}
	r.show(outMessage{Text: text + "\n\n<i>This confirmation expires in 2 minutes.</i>", Keys: keyboard{
		{{Text: yes, Data: "ok:" + tok, Style: "danger"}, {Text: "Cancel", Data: "no:" + tok}},
	}})
}

func (r *req) confirmed(tok string, yes bool) {
	cf := r.c.confirms[tok]
	delete(r.c.confirms, tok)
	if !yes {
		r.say("Cancelled", false)
		r.show(r.b.home(r.ctx))
		return
	}
	if cf == nil || time.Now().After(cf.expires) {
		r.say("This confirmation expired. Please try again.", true)
		r.show(r.b.home(r.ctx))
		return
	}
	cf.run(r)
}

// panelLink is a URL button to a panel page, if the panel URL is set.
// withPanelLink puts a panel link row before the last row of k, if the
// panel address is set. Telegram rejects keyboards with empty rows.
func (b *Bot) withPanelLink(k keyboard, text, path string) keyboard {
	l := b.panelLink(text, path)
	if l == nil || len(k) == 0 {
		return k
	}
	return append(k[:len(k)-1:len(k)-1], l, k[len(k)-1])
}

func (b *Bot) panelLink(text, path string) []button {
	base := b.d.Settings.Get().TelegramPanelURL
	if base == "" {
		return nil
	}
	return []button{{Text: text, URL: base + path}}
}
