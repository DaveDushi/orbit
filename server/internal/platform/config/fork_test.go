package config

import "testing"

// Fork: every setting of the production env must be accepted (an unknown ORBIT_* key stops the server).
func TestForkSettings(t *testing.T) {
	config, err := FromEnvironment(production(map[string]string{
		"ORBIT_AGENT_URL":              "http://127.0.0.1:4100",
		"ORBIT_AGENT_SECRET":           "secret",
		"ORBIT_AGENT_SANDBOX_KEY_FILE": "/etc/orbit/sandbox.key",
		"ORBIT_MEDIA_SANDBOX":          "off",
		"ORBIT_PUBLIC_HOOKS_URL":       "https://hooks.example/",
		"ORBIT_PUBLIC_MCP_URL":         " https://mcp.example ",
		"ORBIT_PUBLIC_APP_URL":         "https://app.example",
		"ORBIT_APNS_KEY":               "key",
		"ORBIT_APNS_KEY_ID":            "id",
		"ORBIT_APNS_TEAM_ID":           "team",
		"ORBIT_APNS_SANDBOX":           "true",
		"ORBIT_CLOUD_BROWSER_SOCKET":   "/run/orbit-cloud-browser.sock",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := config.HTTP.HooksOrigin(); got != "https://hooks.example" {
		t.Errorf("hooks origin %q", got)
	}
	if got := config.HTTP.MCPOrigin(); got != "https://mcp.example" {
		t.Errorf("mcp origin %q", got)
	}
	if got := config.HTTP.AppOrigin(); got != "https://app.example" {
		t.Errorf("app origin %q", got)
	}
	if got := config.MailContentOrigin(); got != "https://app.example" {
		t.Errorf("mail content origin %q", got)
	}
	own := "https://mail-content.example/"
	config.Mail.ContentOrigin = &own
	if got := config.MailContentOrigin(); got != "https://mail-content.example" {
		t.Errorf("set mail content origin %q", got)
	}
	if got := (&Config{}).MailContentOrigin(); got != "" {
		t.Errorf("default mail content origin %q", got)
	}
	if !config.APNS.Sandbox || config.APNS.Topic != "com.easytomanage.orbit" {
		t.Errorf("apns %+v", config.APNS)
	}
	if got := (HTTPConfig{PublicOrigin: "https://orbit.example/"}).HooksOrigin(); got != "https://orbit.example" {
		t.Errorf("default hooks origin %q", got)
	}
	for key, value := range map[string]string{
		"ORBIT_PUBLIC_MCP_URL": "https://mcp.example/mcp",
		"ORBIT_PUBLIC_APP_URL": "app.example",
	} {
		env := production(map[string]string{key: value, "ORBIT_APNS_KEY": "k", "ORBIT_APNS_KEY_ID": "i", "ORBIT_APNS_TEAM_ID": "t"})
		if got := invalidKey(t, env); got != key {
			t.Errorf("%s=%s: invalid key %s", key, value, got)
		}
	}
}

// Fork: upstream's release check is off unless ORBIT_UPDATE_CHECK=true.
func TestForkUpdateCheckIsOffByDefault(t *testing.T) {
	config, err := FromEnvironment(production(map[string]string{}))
	if err != nil || !config.NoUpdateCheck {
		t.Fatal(err, config.NoUpdateCheck)
	}
	config, err = FromEnvironment(production(map[string]string{"ORBIT_UPDATE_CHECK": "true"}))
	if err != nil || config.NoUpdateCheck {
		t.Fatal(err, config.NoUpdateCheck)
	}
}

// Fork: wrong ORBIT_APNS_* settings start the server with iPhone push off and a reason to log, never a config
// error.
func TestForkWrongAPNSSettingsTurnPushOff(t *testing.T) {
	for name, values := range map[string]map[string]string{
		"unreadable key file": {"ORBIT_APNS_KEY_FILE": "/nonexistent/apns.p8", "ORBIT_APNS_KEY_ID": "i", "ORBIT_APNS_TEAM_ID": "t"},
		"bad sandbox":         {"ORBIT_APNS_KEY": "k", "ORBIT_APNS_KEY_ID": "i", "ORBIT_APNS_TEAM_ID": "t", "ORBIT_APNS_SANDBOX": "yes"},
		"no key id":           {"ORBIT_APNS_KEY": "k", "ORBIT_APNS_TEAM_ID": "t"},
	} {
		config, err := FromEnvironment(production(values))
		if err != nil || config.APNS != nil || config.APNSError == "" {
			t.Errorf("%s: err %v, apns %v, reason %q", name, err, config.APNS, config.APNSError)
		}
	}
	config, err := FromEnvironment(production(map[string]string{}))
	if err != nil || config.APNS != nil || config.APNSError != "" {
		t.Fatal(err, config.APNS, config.APNSError)
	}
}
