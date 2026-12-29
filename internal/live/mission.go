package live

import (
	"cmp"
	"slices"
	"sort"
	"strings"

	"github.com/osesantos/bobiverse/internal/game"
)

// missionPayload finds a location event: the payload itself (event.discovered) or report.location_event (scan.completed).
func missionPayload(p map[string]any) (map[string]any, bool) {
	if report, ok := p["report"].(map[string]any); ok {
		if ev, ok := report["location_event"].(map[string]any); ok {
			return ev, true
		}
	}
	_, hasDesignation := p["designation"].(string)
	_, hasCriteria := p["criteria"].([]any)
	return p, hasDesignation && hasCriteria
}

func str(p map[string]any, k string) string { v, _ := scalar(p[k]); return v }

func num(v any) int {
	f, _ := v.(float64)
	return int(f)
}

// mission maps a location event onto game.Mission; nil when the payload carries none.
// Required amounts come from criteria; delivered amounts from progress, read leniently because its shape is undocumented.
func mission(p map[string]any) *game.Mission {
	ev, ok := missionPayload(p)
	if !ok {
		return nil
	}
	m := &game.Mission{
		Designation: str(ev, "designation"), Location: str(ev, "location"), Title: cmp.Or(str(ev, "title"), str(ev, "event_type")),
		Type: str(ev, "event_type"), Category: str(ev, "category"), Status: str(ev, "status"), Tier: num(ev["tier"]),
		Broadcast: str(ev, "broadcast_message"), Description: str(ev, "description"),
	}
	have := map[string]int{}
	if prog, ok := ev["progress"].(map[string]any); ok {
		m.Met, _ = prog["met"].(bool)
		if opts, ok := prog["options"].([]any); ok && len(opts) > 0 {
			opt, _ := opts[0].(map[string]any)
			list, _ := opt["resources"].([]any)
			for _, r := range list {
				rm, _ := r.(map[string]any)
				name := cmp.Or(str(rm, "resource_type"), str(rm, "resource"), str(rm, "name"), str(rm, "type"))
				have[name] = num(rm["current"])
			}
		}
	}
	if crit, ok := ev["criteria"].([]any); ok && len(crit) > 0 {
		c, _ := crit[0].(map[string]any)
		res, _ := c["resources"].(map[string]any)
		for _, name := range resourceOrder(res) {
			m.Needs = append(m.Needs, game.Need{Resource: name, Have: have[name], Required: num(res[name])})
		}
	}
	if rw, ok := ev["rewards"].(map[string]any); ok {
		m.RewardXP = num(rw["xp"])
		m.RewardResources = map[string]int{}
		if res, ok := rw["resources"].(map[string]any); ok {
			for k, v := range res {
				m.RewardResources[k] = num(v)
			}
		}
		for _, k := range []string{"blueprints", "devices"} {
			if xs, ok := rw[k].([]any); ok {
				for _, x := range xs {
					v, _ := scalar(x)
					m.RewardItems = append(m.RewardItems, v)
				}
			}
		}
		keys := make([]string, 0, len(rw))
		for k := range rw {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if slices.Contains([]string{"xp", "resources", "blueprints", "devices"}, k) {
				continue
			}
			if v, ok := scalar(rw[k]); ok && v != "" {
				m.RewardOther = append(m.RewardOther, [2]string{strings.ReplaceAll(k, "_", " "), strings.ReplaceAll(v, "_", " ")})
			}
		}
	}
	return m
}

// missionKeys are payload keys the mission card already shows, so they stay out of the header and detail.
var missionKeys = []string{"designation", "event_type", "tier", "status", "title", "description", "broadcast_message",
	"category", "criteria", "rewards", "progress", "discovered_at", "completed_at", "location_name"}

// withoutMission drops what the mission card shows: report.location_event, or the mission keys themselves.
func withoutMission(p map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range p {
		out[k] = v
	}
	if report, ok := p["report"].(map[string]any); ok {
		r := map[string]any{}
		for k, v := range report {
			if k != "location_event" {
				r[k] = v
			}
		}
		out["report"] = r
		return out
	}
	for _, k := range missionKeys {
		delete(out, k)
	}
	return out
}

// tree renders nested JSON as indented "key: value" lines: no braces or quotes, real line breaks, empty values skipped.
func tree(v any, indent int) string {
	pad := strings.Repeat("  ", indent)
	var lines []string
	switch v := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			label := pad + strings.ReplaceAll(k, "_", " ") + ":"
			switch child := v[k].(type) {
			case map[string]any, []any:
				if sub := tree(child, indent+1); sub != "" {
					lines = append(lines, label, sub)
				}
			default:
				s, _ := scalar(child)
				switch {
				case s == "":
				case strings.Contains(s, "\n"):
					lines = append(lines, label, indentLines(s, pad+"  "))
				default:
					lines = append(lines, label+" "+s)
				}
			}
		}
	case []any:
		for _, item := range v {
			sub := tree(item, indent+1)
			if _, scalarItem := scalar(item); scalarItem {
				s, _ := scalar(item)
				sub = pad + "  " + s
			}
			if sub == "" {
				continue
			}
			rows := strings.Split(sub, "\n")
			for i := range rows {
				rows[i] = strings.TrimPrefix(rows[i], pad+"  ")
			}
			lines = append(lines, pad+"- "+strings.Join(rows, "\n"+pad+"  "))
		}
	}
	return strings.Join(lines, "\n")
}

func indentLines(s, pad string) string {
	return pad + strings.ReplaceAll(s, "\n", "\n"+pad)
}
