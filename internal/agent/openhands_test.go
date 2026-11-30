package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/gateway"
)

// openhandsHome is a home with OpenHands' settings.json and one LLM profile
// they name, and DeepSeek saved as a provider magpie serves.
func openhandsHome(t *testing.T) (home, path, profile string) {
	t.Helper()
	home, _ = museHome(t)
	dir := filepath.Join(home, ".openhands")
	return home, filepath.Join(dir, "settings.json"), filepath.Join(dir, "profiles", "work.json")
}

func TestOpenHands(t *testing.T) {
	home, path, profile := openhandsHome(t)
	os.MkdirAll(filepath.Dir(profile), 0o755)
	// a user's own: Anthropic's endpoint and key, their model, a header and
	// a setting in the llm block, and a profile their settings name
	orig := `{
  "schema_version": 7,
  "agent_settings": {
    "schema_version": 10,
    "agent_kind": "openhands",
    "agent": "CodeActAgent",
    "llm": {
      "model": "anthropic/claude-sonnet-5-5",
      "base_url": "https://api.anthropic.com",
      "api_key": "sk-ant-user",
      "extra_headers": {"X-Team": "a", "User-Agent": "Mine/1.0"},
      "timeout": 300
    }
  },
  "conversation_settings": {"max_iterations": 10},
  "active_profile": "work"
}
`
	profOrig := `{
  "schema_version": 1,
  "model": "anthropic/claude-sonnet-5-5",
  "base_url": "https://api.anthropic.com",
  "api_key": "sk-ant-user",
  "timeout": 300,
  "usage_id": "work"
}
`
	os.WriteFile(path, []byte(orig), 0o644)
	os.WriteFile(profile, []byte(profOrig), 0o644)
	read := func(p string) map[string]any {
		t.Helper()
		var m map[string]any
		b, _ := os.ReadFile(p)
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
		return m
	}
	var want, wantProf map[string]any
	json.Unmarshal([]byte(orig), &want)
	json.Unmarshal([]byte(profOrig), &wantProf)

	a := openhands(home)
	if a.Path != path || !a.Detected() {
		t.Fatalf("path: %q detected %v", a.Path, a.Detected())
	}
	f := a.Field("model")
	if f.Get() != "anthropic/claude-sonnet-5-5" || a.Check() != "" {
		t.Fatalf("own: %q %q", f.Get(), a.Check())
	}
	var vals []string
	for _, o := range f.Options(a.Values()) {
		vals = append(vals, o.Value)
	}
	if !strings.Contains(strings.Join(vals, " "), "anthropic/claude-sonnet-5-5 magpie/deepseek/pro") {
		t.Fatalf("options: %v", vals)
	}

	// magpie's wiring goes into the settings' llm block and the profile the
	// settings name: a conversation started from an agent profile reads the
	// latter
	for range 2 { // twice: the user's values stashed once
		if err := f.Set("magpie/deepseek/pro"); err != nil {
			t.Fatal(err)
		}
	}
	key := gateway.TokenFor("openhands")
	llm := read(path)["agent_settings"].(map[string]any)["llm"].(map[string]any)
	if llm["model"] != "openai/deepseek/pro" || llm["base_url"] != gateway.URL()+"/v1" || llm["api_key"] != key {
		t.Fatalf("llm: %v", llm)
	}
	if h := llm["extra_headers"].(map[string]any); h["User-Agent"] != "OpenHands" || h["X-Team"] != "a" {
		t.Fatalf("headers: %v", h)
	}
	if llm["timeout"] != float64(300) {
		t.Fatalf("settings kept: %v", llm)
	}
	if cs := read(path)["conversation_settings"].(map[string]any); cs["max_iterations"] != float64(10) {
		t.Fatalf("conversation settings: %v", cs)
	}
	p := read(profile)
	if p["model"] != "openai/deepseek/pro" || p["base_url"] != gateway.URL()+"/v1" || p["api_key"] != key {
		t.Fatalf("profile: %v", p)
	}
	if h := p["extra_headers"].(map[string]any); h["User-Agent"] != "OpenHands" {
		t.Fatalf("profile headers: %v", p)
	}
	if p["schema_version"] != float64(1) || p["timeout"] != float64(300) || p["usage_id"] != "work" {
		t.Fatalf("profile kept: %v", p)
	}
	if f.Get() != "magpie/deepseek/pro" || a.Check() != "" {
		t.Fatalf("on: %q %q", f.Get(), a.Check())
	}
	// the key is plain text: OpenHands decrypts a Fernet token and takes
	// any other value as it is
	if strings.HasPrefix(p["api_key"].(string), "gAAAAA") {
		t.Fatalf("profile key is encrypted: %v", p["api_key"])
	}

	// the profile the settings name is the one a conversation starts on:
	// drift there is what Check names, and Sync puts back
	b, _ := os.ReadFile(profile)
	os.WriteFile(profile, []byte(strings.Replace(string(b), gateway.URL()+"/v1", "http://elsewhere/v1", 1)), 0o644)
	if !strings.Contains(a.Check(), "http://elsewhere/v1") {
		t.Fatalf("check: %q", a.Check())
	}
	if err := a.Sync(); err != nil {
		t.Fatal(err)
	}
	if p := read(profile); p["base_url"] != gateway.URL()+"/v1" || a.Check() != "" {
		t.Fatalf("sync: %v %q", p, a.Check())
	}
	os.WriteFile(profile, b, 0o644)

	// stepping out puts back what the user had, in both files
	if err := f.Set(""); err != nil {
		t.Fatal(err)
	}
	if m, p := read(path), read(profile); !reflect.DeepEqual(m, want) || !reflect.DeepEqual(p, wantProf) {
		mj, _ := json.MarshalIndent(m, "", " ")
		wj, _ := json.MarshalIndent(want, "", " ")
		pj, _ := json.MarshalIndent(p, "", " ")
		qj, _ := json.MarshalIndent(wantProf, "", " ")
		t.Fatalf("restore settings:\n%s\nwant:\n%s\nprofile:\n%s\nwant:\n%s", mj, wj, pj, qj)
	}

	// a model of the user's own steps magpie out too, and stays where a
	// conversation starts
	if err := f.Set("magpie/deepseek/flash"); err != nil {
		t.Fatal(err)
	}
	if err := f.Set("openai/gpt-6.2-sol"); err != nil {
		t.Fatal(err)
	}
	m, p := read(path), read(profile)
	if m["agent_settings"].(map[string]any)["llm"].(map[string]any)["api_key"] != "sk-ant-user" ||
		p["model"] != "openai/gpt-6.2-sol" || p["api_key"] != "sk-ant-user" {
		t.Fatalf("own model: %v %v", m, p)
	}

	// a profile magpie made for a name the settings point at goes again
	os.Remove(profile)
	if err := f.Set("magpie/deepseek/flash"); err != nil {
		t.Fatal(err)
	}
	if p := read(profile); p["model"] != "openai/deepseek/flash" || p["schema_version"] != float64(1) {
		t.Fatalf("made: %v", p)
	}
	if err := f.Set(""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(profile); !os.IsNotExist(err) {
		b, _ := os.ReadFile(profile)
		t.Fatalf("made profile left: %s", b)
	}
	if llm := read(path)["agent_settings"].(map[string]any)["llm"].(map[string]any); llm["model"] != "anthropic/claude-sonnet-5-5" {
		t.Fatalf("settings after made profile: %v", llm)
	}
}

// OpenHands without an active profile keeps the LLM in settings.json alone.
func TestOpenHandsNoProfile(t *testing.T) {
	home, path, _ := openhandsHome(t)
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(`{"schema_version": 7, "agent_settings": {"agent": "CodeActAgent"}}`), 0o644)
	a := openhands(home)
	if err := a.Field("model").Set("magpie/deepseek/pro"); err != nil {
		t.Fatal(err)
	}
	if v, _ := edit.GetJSON(path, "agent_settings.llm.model"); v != "openai/deepseek/pro" {
		t.Fatalf("model: %q", v)
	}
	if v, _ := edit.GetJSON(path, "agent_settings.llm.extra_headers.User-Agent"); v != "OpenHands" {
		t.Fatalf("header: %q", v)
	}
	if a.Check() != "" || a.Field("model").Get() != "magpie/deepseek/pro" {
		t.Fatalf("on: %q %q", a.Field("model").Get(), a.Check())
	}
	if err := a.Field("model").Set(""); err != nil {
		t.Fatal(err)
	}
	if v, _ := edit.GetJSON(path, "agent_settings.llm.model"); v != "" {
		t.Fatalf("restore: %q", v)
	}
	if _, ok := edit.GetJSON(path, "agent_settings.llm.base_url"); ok {
		t.Fatal("base_url left")
	}
}
