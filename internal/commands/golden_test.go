package commands

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/commands.json")

// testdata/commands.json is the catalogue as data, with one built request per command. The Android app loads a
// copy and checks it builds the same requests, so the two clients share one list of commands.
func TestGoldenCatalogue(t *testing.T) {
	got, err := json.MarshalIndent(export(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *update {
		if err := os.WriteFile("testdata/commands.json", got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/commands.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("testdata/commands.json is stale: run `go test ./internal/commands -run Golden -update`, then copy it to the Android app's assets")
	}
}

type exportArg struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Required bool     `json:"required,omitempty"`
	Hint     string   `json:"hint,omitempty"`
	Key      string   `json:"key,omitempty"`
	Choices  []string `json:"choices,omitempty"`
}

type exportCommand struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Summary     string         `json:"summary"`
	Scope       string         `json:"scope"`
	Tier        string         `json:"tier"`
	Preview     bool           `json:"preview,omitempty"`
	Directive   string         `json:"directive,omitempty"`
	Controller  string         `json:"controller,omitempty"`
	Patch       map[string]any `json:"patch,omitempty"` // the PATCH body of a settings change, offered on Types whatever available_commands says
	Types       []string       `json:"types,omitempty"`
	Method      string         `json:"method,omitempty"` // REST calls: method and path template ({code} and {arg})
	Path        string         `json:"path,omitempty"`
	Invalidates []string       `json:"invalidates"`
	Args        []exportArg    `json:"args"`
}

type exportRequest struct {
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Body   map[string]any `json:"body"`
}

type exportExample struct {
	Command int               `json:"command"` // index into commands
	Target  string            `json:"target"`
	Args    map[string]string `json:"args"`
	Request exportRequest     `json:"request"`
	Preview *exportRequest    `json:"preview,omitempty"`
}

var (
	scopeNames = []string{"replicant", "device", "event", "job", "location"}
	kindNames  = []string{"text", "resource", "resource_list", "site", "device_code", "device_list", "resource_names", "ratios", "bool", "place", "number", "vector", "device_counts"}
	// samples fill every arg of an example with a valid value of its kind.
	samples = map[ArgKind]string{
		Text: "SOL-BELT-1", Place: "SOL-BELT-1", Resource: "carbon", ResourceList: "250 conductive, 100 silicates", Site: "SOL-4-SAL-1",
		DeviceCode: "A1B2C3D4", DeviceList: "a1b2c3d4, E5F60718", ResourceNames: "carbon, rares", Ratios: "0.5 structural, 0.25 conductive", Bool: "yes",
		Number: "3", Vector: "-372.5, 13.1, 0", DeviceCounts: "5 point_defence_array",
	}
)

func export() map[string]any {
	var cmds []exportCommand
	var examples []exportExample
	for i, c := range Catalogue {
		ec := exportCommand{Name: c.Name, Title: c.Title(), Summary: c.Summary, Scope: scopeNames[c.Scope], Tier: c.Tier.String(), Preview: c.Preview,
			Directive: c.Directive, Controller: c.Controller, Patch: c.Patch, Types: c.Types, Method: c.Method, Path: c.Path, Invalidates: c.Invalidates("{replicant}"), Args: []exportArg{}}
		args := map[string]string{}
		for _, a := range c.Args {
			ec.Args = append(ec.Args, exportArg{Name: a.Name, Kind: kindNames[a.Kind], Required: a.Required, Hint: a.Hint, Key: a.Key, Choices: a.Choices})
			args[a.Name] = samples[a.Kind]
			if len(a.Choices) > 0 {
				args[a.Name] = a.Choices[0]
			}
		}
		cmds = append(cmds, ec)
		target := "57F0F6C8"
		if c.Scope == Event {
			target = "SOL-2/SOL-2-EVT-001"
		}
		r, err := c.Build(target, args)
		if err != nil {
			panic(c.Title() + ": " + err.Error())
		}
		ex := exportExample{Command: i, Target: target, Args: args, Request: exportRequest{r.Method, r.Path, r.Body}}
		if p, ok, _ := c.BuildPreview(target, args); ok {
			ex.Preview = &exportRequest{p.Method, p.Path, p.Body}
		}
		examples = append(examples, ex)
	}
	return map[string]any{"commands": cmds, "examples": examples, "resources": Resources}
}
