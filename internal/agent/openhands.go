package agent

// OpenHands Agent Canvas (docs.openhands.dev, the desktop app over the
// OpenHands SDK) keeps its settings in ~/.openhands: settings.json holds an
// LLM block at agent_settings.llm (model, base_url, api_key, extra_headers)
// and active_profile, the name of the LLM profile the app has selected;
// that profile is profiles/<name>.json, the same keys at its top level and
// a schema_version of its own. A conversation started from an agent profile
// takes its LLM from the profile's llm_profile_ref, so that file is what a
// new conversation runs on, while settings.json's block is what the app
// starts on without one: magpie writes both and keeps them together.
//
// The model is LiteLLM's "<provider>/<model>", openai/<model> for the
// gateway's OpenAI-compatible /v1. api_key is written as plain text:
// OpenHands decrypts a value that begins as a Fernet token and takes any
// other as it is (openhands/sdk/utils/pydantic_secrets.py), encrypting it
// on the app's next save. LiteLLM sends a User-Agent of its own, so magpie
// writes extra_headers.User-Agent saying OpenHands, which the gateway names
// the requests by; a header the user keeps there stays.
//
// What the user had under every key magpie writes is stashed first and put
// back when magpie steps out of the profile (Disconnect); a profile file
// magpie made for a name the settings point at goes again with it.

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/edit"
)

const openhandsID = "openhands"

var openhandsKeys = []string{"model", "base_url", "api_key", "extra_headers.User-Agent"}

// openhandsBlock is one of the two LLM blocks: path is the file, base the
// block's path in it ("" for a profile's top level).
type openhandsBlock struct {
	path string
	base string
}

// under is k's path in the file.
func (b openhandsBlock) under(k string) string {
	if b.base == "" {
		return k
	}
	return b.base + "." + k
}

func (b openhandsBlock) get(k string) string {
	v, _ := edit.GetJSON(b.path, b.under(k))
	return v
}

func (b openhandsBlock) set(k string, v any) error {
	return edit.SetJSON(b.path, edit.KV{Path: b.under(k), Value: v})
}

func (b openhandsBlock) del(k string) error { return edit.DelJSON(b.path, b.under(k)) }

func openhands(home string) *Agent { return openhandsAt(here(home)) }

func openhandsAt(at place) *Agent {
	dir := at.join(".openhands")
	path := filepath.Join(dir, "settings.json")
	profiles := filepath.Join(dir, "profiles")
	gatewayV1 := at.v1()
	key := func() string { return agentKeyAt(openhandsID, at.gw()) }
	settings := openhandsBlock{path, "agent_settings.llm"}
	// profile is the LLM profile active_profile names, "" when the settings
	// name none (or a name that isn't a profile's file name)
	profile := func() string {
		name, _ := edit.GetJSON(path, "active_profile")
		if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
			return ""
		}
		return filepath.Join(profiles, name+".json")
	}
	// blocks are the LLM blocks magpie writes: the settings' own, and the
	// active profile's when the settings name one
	blocks := func() []openhandsBlock {
		out := []openhandsBlock{settings}
		if p := profile(); p != "" {
			out = append(out, openhandsBlock{p, ""})
		}
		return out
	}
	// active is what a conversation started here runs on: the profile
	// settings name, else the settings' own llm block
	active := func() openhandsBlock {
		for _, b := range blocks() {
			if b.base == "" {
				return b
			}
		}
		return settings
	}
	// ours: the block's model goes through magpie's gateway, whether by the
	// address magpie wrote or by a model of magpie's under openai/
	ours := func(b openhandsBlock) bool {
		ref, ok := strings.CutPrefix(b.get("model"), "openai/")
		return ok && (b.get("base_url") == gatewayV1 || isMagpie(ref))
	}
	get := func() string {
		m := active().get("model")
		if ref, ok := strings.CutPrefix(m, "openai/"); ok && ours(active()) {
			return magpieID + "/" + ref
		}
		return m
	}
	// wire writes the gateway, magpie's key and the model as OpenHands and
	// LiteLLM spell them into b
	wire := func(b openhandsBlock, ref string) error {
		// a profile OpenHands reads says its schema version first
		if b.base == "" && !isFile(b.path) {
			if err := b.set("schema_version", 1); err != nil {
				return err
			}
		}
		for _, kv := range []struct {
			k string
			v any
		}{
			{"model", "openai/" + ref},
			{"base_url", gatewayV1},
			{"api_key", key()},
			{"extra_headers.User-Agent", "OpenHands"},
		} {
			if err := b.set(kv.k, kv.v); err != nil {
				return err
			}
		}
		return nil
	}
	// skey is the stash key of k in b
	skey := func(b openhandsBlock, k string) string { return "openhands:" + b.path + ":" + k }
	// madeKey marks a profile file magpie made, which goes again once
	// magpie's keys are taken out of it
	madeKey := func(b openhandsBlock) string { return "openhands:" + b.path + ":made" }
	// take stashes what the user had under every key magpie writes in b,
	// and extra_headers itself where it was there at all
	take := func(b openhandsBlock) {
		m := map[string]string{}
		for _, k := range openhandsKeys {
			if raw, ok := edit.GetJSONRaw(b.path, b.under(k)); ok {
				m[skey(b, k)] = raw
			}
		}
		if raw, ok := edit.GetJSONRaw(b.path, b.under("extra_headers")); ok {
			m[skey(b, "extra_headers")] = raw
		}
		if !isFile(b.path) {
			m[madeKey(b)] = "1"
		}
		if len(m) > 0 {
			stash(m)
		}
	}
	// put puts back what the user had under every key magpie writes in b,
	// and takes magpie's out where they had none; a file magpie made goes
	put := func(b openhandsBlock) error {
		made := unstash(madeKey(b)) != ""
		for _, k := range openhandsKeys {
			was := unstash(skey(b, k))
			var err error
			if was != "" {
				err = b.set(k, json.RawMessage(was))
			} else {
				err = b.del(k)
			}
			if err != nil {
				return err
			}
		}
		// magpie's User-Agent made an extra_headers where the user had
		// none: an emptied one goes again
		if unstash(skey(b, "extra_headers")) == "" {
			if raw, ok := edit.GetJSONRaw(b.path, b.under("extra_headers")); ok && len(gjson.Parse(raw).Map()) == 0 {
				if err := b.del("extra_headers"); err != nil {
					return err
				}
			}
		}
		if made {
			// nothing else was in the file magpie made
			return edit.Remove(b.path)
		}
		return nil
	}
	return atomic(&Agent{
		ID: openhandsID, Name: "OpenHands Agent Canvas", Icon: "openhands",
		Dir: dir, Path: path,
		Notice: func() string {
			if Running(`(^|/)OpenHands( |$)`, `(^|/)openhands( |$)`) {
				return noticeOpenHands.String()
			}
			return ""
		},
		// the gateway's address or key moved: the blocks magpie wrote follow
		Sync: func() error {
			for _, b := range blocks() {
				if !ours(b) {
					continue
				}
				ref, _ := strings.CutPrefix(b.get("model"), "openai/")
				if err := wire(b, ref); err != nil {
					return err
				}
			}
			return nil
		},
		Check: func() string {
			b := active()
			if !ours(b) {
				return ""
			}
			return wiringOff("OpenHands Agent Canvas", b.path, func(k string) (string, bool) {
				v, ok := edit.GetJSON(b.path, b.under(k))
				return v, ok && v != ""
			}, "base_url", gatewayV1, "api_key", key())
		},
		Fields: []Field{{
			Key: "model", Label: "model",
			Get: get,
			Set: func(v string) error {
				if ref, ok := strings.CutPrefix(v, magpieID+"/"); ok && isMagpie(ref) {
					// what the user had, unless magpie stashed it already
					if !ours(active()) {
						for _, b := range blocks() {
							forget(madeKey(b))
							for _, k := range openhandsKeys {
								forget(skey(b, k))
							}
							take(b)
						}
					}
					for _, b := range blocks() {
						if err := wire(b, ref); err != nil {
							return err
						}
					}
					return nil
				}
				// stepping out puts back what the user had
				if ours(active()) {
					for _, b := range blocks() {
						if err := put(b); err != nil {
							return err
						}
					}
				}
				if v == "" {
					return nil
				}
				// a model of the user's own, where a conversation starts
				return active().set("model", v)
			},
			Options: func(cur map[string]string) []Option {
				var own []Option
				if c := cur["model"]; c != "" && !usesMagpie(c) {
					_, id, _ := strings.Cut(c, "/")
					own = append(own, Option{Value: c, Icon: modelIcon("", id)})
				}
				return withVia(group("OpenHands", own), openhandsID, magpieID+"/")
			},
		}},
	}, path, profiles)
}

// what OpenHands says after a change (notice.go): the app hands a new
// conversation the settings it has then, while one already running keeps
// the model it started on
var noticeOpenHands = newNotice("{agent} reads its settings as a session starts — open sessions keep the model they have; new ones use this.")
