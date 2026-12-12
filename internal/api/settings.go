package api

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/sshx"
)

// settingsView is the settings payload sent to the panel. The default
// private key, its passphrase and the Telegram bot token are write-only.
func (s *server) settingsView(cur settings.Settings) (map[string]any, error) {
	b, err := json.Marshal(cur)
	if err != nil {
		return nil, err
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	delete(m, "default_private_key")
	delete(m, "default_key_passphrase")
	m["default_private_key_set"] = cur.DefaultPrivateKey != ""
	delete(m, "telegram_bot_token")
	m["telegram_bot_token_set"] = cur.TelegramBotToken != ""
	m["default_private_key_fingerprint"] = sshx.KeyFingerprint(cur.DefaultPrivateKey, cur.DefaultKeyPassphrase)
	m["ssh_max_connections"] = s.Settings.MaxConnections()
	return m, nil
}

func (s *server) getSettings(c fiber.Ctx) error {
	v, err := s.settingsView(s.Settings.Get())
	if err != nil {
		return err
	}
	return c.JSON(v)
}

func (s *server) updateSettings(c fiber.Ctx) error {
	var patch map[string]json.RawMessage
	if err := readJSON(c, &patch); err != nil {
		return err
	}
	// Read-only fields the panel may echo back.
	for _, k := range []string{"default_private_key_set", "default_private_key_fingerprint", "ssh_max_connections", "telegram_bot_token_set"} {
		delete(patch, k)
	}
	// A new key without a passphrase field means "no passphrase".
	if _, ok := patch["default_private_key"]; ok {
		if _, ok := patch["default_key_passphrase"]; !ok {
			patch["default_key_passphrase"] = json.RawMessage(`""`)
		}
	}
	next, err := s.Settings.Update(c.Context(), patch)
	if err != nil {
		return err
	}
	s.Log.Info("settings updated", "keys", len(patch))
	v, err := s.settingsView(next)
	if err != nil {
		return err
	}
	return c.JSON(v)
}
