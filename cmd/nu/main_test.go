package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func TestHelpAndGlobalOptions(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want []string // in display order
		omit []string
	}{
		{
			[]string{"-h"},
			[]string{"Usage:\n  nu [resource] [verb] [options]\n", "  nu login", "  nu project list", "  nu agent list",
				"Resource Commands:", "  agent ", "  tunnel ",
				"Chat Commands:", "  chat ", "  session ",
				"Authentication Commands:", "  login ", "  whoami ",
				"Configuration Commands:", "  project ", "  status ", "  tenant ",
				"Advanced Commands:", "  apply ", "  completion ",
				"Other Commands:", "  help ", "  options ", "  version ", "nu options"},
			// Like kubectl's, the root's help lists no flags.
			[]string{"--kubeconfig", "modelconfig", "  credential ", "nu [command]\n", "Flags:", "--output", "-h, --help"},
		},
		{
			[]string{"agents", "list", "-h"},
			[]string{"nu agent list", "--all-projects", "--all-tenants", "--output", "nu options"},
			[]string{"--kubeconfig"},
		},
		{
			[]string{"agent", "serve", "-h"},
			[]string{"Basic Flags:", "--help", "--name", "--sandbox", "--turn-timeout", "-v, --verbose",
				"Container Sandbox Flags:", "--harness", "--idle-timeout", "--image", "--workspace",
				"Codex Harness Args:", "Default: --sandbox danger-full-access", "Codex's own sandbox is off", "-- -c model_reasoning_effort=high", "nu options", "Pass --sandbox and/or --harness with --help"},
			[]string{"\nFlags:\n", "--runner", "--kubeconfig", "Claude Harness Args:", "--permission-mode bypassPermissions"},
		},
		{
			[]string{"agent", "connect", "-h", "--harness=claude", "--sandbox", "container"},
			[]string{"Basic Flags:", "--sandbox", "--verbose", "Container Sandbox Flags:", "--harness", "--workspace",
				"Claude Harness Args:", "Default: --permission-mode bypassPermissions", "Claude asks no permissions", "-- --permission-mode plan", "nu options", "Pass --sandbox and/or --harness with --help"},
			[]string{"--name", "--runner", "--kubeconfig", "Codex Harness Args:", "--sandbox danger-full-access"},
		},
		{
			[]string{"agent", "serve", "--sandbox", "container", "--harness", "claude", "--help"},
			[]string{"Basic Flags:", "Container Sandbox Flags:", "Claude Harness Args:", "--permission-mode bypassPermissions"},
			[]string{"Codex Harness Args:", "--sandbox danger-full-access"},
		},
		{
			[]string{"agent", "connect", "--help"},
			[]string{"Basic Flags:", "Container Sandbox Flags:", "Codex Harness Args:", "--sandbox danger-full-access"},
			[]string{"Claude Harness Args:", "--permission-mode bypassPermissions"},
		},
		// The verbs every kind has come first, then the noun's own groups.
		{
			[]string{"agent", "-h"},
			[]string{"Basic Commands:", "  delete ", "  describe ", "  edit ", "  get ", "  list ",
				"Agent Commands:", "  create ", "  skill ", "  update ",
				"Local Run Commands:", "  connect ", "  serve "},
			[]string{"Available Commands:"},
		},
		{
			[]string{"tunnel", "-h"},
			[]string{"Basic Commands:", "  delete ", "  list ", "Tunnel Commands:", "  create "},
			[]string{"Available Commands:"},
		},
		{
			[]string{"project", "-h"},
			[]string{"Basic Commands:", "  delete ", "Delete a project", "  edit ", "  list ", "Project Commands:", "  create "},
			[]string{"Available Commands:"},
		},
		{
			[]string{"tenant", "-h"},
			[]string{"Basic Commands:", "  delete ", "  list "},
			[]string{"Available Commands:"},
		},
		// The helper the local agent runs is not in the help.
		{
			[]string{"mcp", "-h"},
			[]string{"Required capabilities: agents, connections, mcp", "Basic Commands:", "  delete ", "  list ",
				"MCP Commands:", "  create ", "Local Agent Commands:", "  install ", "  login ", "  logout ", "  uninstall "},
			[]string{"Available Commands:", "headers"},
		},
		// A noun that is not a kind has no basic verbs.
		{
			[]string{"session", "-h"},
			[]string{"Available Commands:", "  cancel ", "  list ", "  view "},
			[]string{"Basic Commands:"},
		},
		{
			[]string{"options"},
			[]string{"--kubeconfig", "--project", "--tenant"},
			[]string{"--output", "--all-namespaces", "--namespace", "--context"},
		},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			root := newRoot()
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetArgs(tt.args)
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			rest := out.String()
			for _, want := range tt.want {
				var found bool
				_, rest, found = strings.Cut(rest, want)
				if !found {
					t.Fatalf("missing or out of order %q in:\n%s", want, &out)
				}
			}
			for _, omit := range tt.omit {
				if strings.Contains(out.String(), omit) {
					t.Errorf("unexpected %q in:\n%s", omit, &out)
				}
			}
		})
	}
}

// Every command that takes the name of something that exists, and every flag
// that names an Agent, a model, a harness or a selection, completes it on Tab.
func TestNamesComplete(t *testing.T) {
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		if words := strings.Fields(cmd.Use); len(words) > 1 && cmd.Name() != "create" && offersNothing(cmd.ValidArgsFunction) {
			// NAME, [NAME] and [NAME|-] take a name, [--name NAME] does not.
			switch strings.Trim(words[1], "[]|-") {
			case "NAME", "SKILL", "SESSION":
				t.Errorf("%s takes a %s but does not complete it", cmd.CommandPath(), words[1])
			}
		}
		cmd.Flags().VisitAll(func(f *pflag.Flag) {
			switch f.Name {
			case "agent", "model", "harness", "sandbox", "project", "tenant", "context", "resume":
				if _, ok := cmd.GetFlagCompletionFunc(f.Name); !ok {
					t.Errorf("%s --%s does not complete", cmd.CommandPath(), f.Name)
				}
			}
		})
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(newRoot())
}

// A command that creates or changes a resource with a Ready condition
// waits for it with --wait and --timeout (DESIGN.md#flags), and so does
// nu connection install, which starts what makes one ready. nu tunnel
// create always waits, for the URLs it prints, and skill commands always
// wait. delete has kubectl's --wait, for the resource to be gone.
func TestCreatesHaveAWait(t *testing.T) {
	waits := map[string]bool{
		"nu tenant create":   true,
		"nu provider create": true, "nu provider setup": true, "nu credentialrequest setup": true,
		"nu agent create": true, "nu agent update": true,
		"nu connection create": true, "nu connection install": true,
		"nu trigger create": true, "nu mcp create": true,
	}
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		deletes := cmd.Name() == "delete" || !cmd.HasParent() // nu KIND delete NAME
		for _, flag := range []string{"wait", "timeout"} {
			if deletes {
				break
			}
			if has := cmd.Flags().Lookup(flag) != nil; has != waits[cmd.CommandPath()] {
				t.Errorf("%s has --%s: %t, want %t", cmd.CommandPath(), flag, has, waits[cmd.CommandPath()])
			}
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(newRoot())
}

// Every command that creates or changes resources takes --dry-run and -o
// (DESIGN.md#arguments-and-flags). edit has none, as kubectl's has none.
func TestWritesHaveADryRun(t *testing.T) {
	writes := map[string]bool{
		"nu agent create": true, "nu agent update": true, "nu agent serve": true,
		"nu agent skill add": true, "nu agent skill upgrade": true, "nu agent skill remove": true,
		"nu agent mcp add": true, "nu agent mcp remove": true,
		"nu project create": true, "nu tunnel": true, "nu tunnel create": true,
		"nu create": true, "nu agent delete": true, "nu project delete": true,
		"nu tenant create": true, "nu tenant delete": true, "nu tunnel delete": true,
		"nu provider delete": true, "nu provider create": true,
		"nu credentialrequest delete": true,
		"nu connection create":        true, "nu connection delete": true,
		"nu trigger create": true, "nu trigger delete": true,
		"nu mcp create": true, "nu mcp delete": true,
		"nu": true, // for nu KIND delete NAME
	}
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		dry := cmd.Flags().Lookup("dry-run") != nil
		if dry != writes[cmd.CommandPath()] {
			t.Errorf("%s has --dry-run: %t, want %t", cmd.CommandPath(), dry, writes[cmd.CommandPath()])
		}
		if dry && cmd.Flags().Lookup("output") == nil {
			t.Errorf("%s has --dry-run without -o", cmd.CommandPath())
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(newRoot())
}

// The help shows only the commands of a group once a noun has groups, so
// a verb added without one would be missing from it.
func TestGroupedNounsGroupEveryVerb(t *testing.T) {
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		for _, child := range cmd.Commands() {
			if len(cmd.Groups()) > 0 && child.IsAvailableCommand() && child.GroupID == "" {
				t.Errorf("%s has groups, but %s is in none: the help would leave it out", cmd.CommandPath(), child.Name())
			}
			walk(child)
		}
	}
	walk(newRoot())
}

// Commands behind a Tenant capability name it at the top of their help, and
// basic commands name none (DESIGN.md#capabilities-and-solutions).
func TestHelpNamesRequiredCapabilities(t *testing.T) {
	want := map[string]string{
		"nu provider": "agents, credentials", "nu provider create": "agents, credentials", "nu provider setup": "agents, credentials",
		"nu credentialrequest": "credentials", "nu credentialrequest setup": "credentials",
		"nu agent":               "agents",
		"nu agent create":        "agents",
		"nu agent update":        "agents",
		"nu agent skill list":    "agents",
		"nu agent skill add":     "agents",
		"nu agent skill upgrade": "agents",
		"nu agent skill remove":  "agents",
		"nu agent mcp list":      "agents, connections, mcp",
		"nu agent mcp add":       "agents, connections, mcp",
		"nu agent mcp remove":    "agents, connections, mcp",
		"nu agent serve":         "agents, tunnels, local-agents",
		"nu agent connect":       "agents, tunnels, local-agents",
		"nu chat":                "agents",
		"nu session":             "agents",
		"nu session list":        "agents",
		"nu session view":        "agents",
		"nu session cancel":      "agents",
		"nu tunnel":              "tunnels",
		"nu tunnel create":       "tunnels",
		"nu connection":          "connections",
		"nu connection create":   "connections",
		"nu connection install":  "connections",
		"nu trigger":             "agents, connections, triggers",
		"nu trigger create":      "agents, connections, triggers",
		"nu mcp":                 "agents, connections, mcp",
		"nu mcp create":          "agents, connections, mcp",
		"nu mcp install":         "agents, connections, mcp",
		"nu mcp login":           "agents, connections, mcp",
		"nu mcp logout":          "agents, connections, mcp",
	}
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		got := ""
		if line, _, _ := strings.Cut(cmd.Long, "\n"); strings.HasPrefix(line, "Required capabilities: ") {
			got = strings.TrimPrefix(line, "Required capabilities: ")
		}
		if got != want[cmd.CommandPath()] {
			t.Errorf("%s requires %q in its help, want %q", cmd.CommandPath(), got, want[cmd.CommandPath()])
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(newRoot())
}

func TestLocalAgentFlagErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"serve", "--claude-permission-mode=plan"}, "unknown flag: --claude-permission-mode"},
		{[]string{"connect", "reviewer", "--codex-sandbox=", "--harness", "claude"}, "unknown flag: --codex-sandbox"},
		{[]string{"serve", "--help", "--claude-permission-mode=plan"}, "unknown flag: --claude-permission-mode"},
		{[]string{"serve", "--harness=claude", "--", "--output-format=text"}, "--output-format is managed"},
		{[]string{"connect", "--sandbox=other", "--help"}, `unknown sandbox "other" (available: container)`},
		{[]string{"serve", "--harness=other", "--help"}, `unknown harness "other" for sandbox "container" (available: claude, codex)`},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			root := newRoot()
			root.SilenceErrors = true
			root.SetArgs(append([]string{"agent"}, tc.args...))
			if err := root.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestAgentWithoutVerbShowsHelp(t *testing.T) {
	for _, noun := range []string{"agent", "agents"} {
		root := newRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs([]string{noun})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "nu agent [command]") || !strings.Contains(out.String(), "nu chat") {
			t.Errorf("%s help: %s", noun, &out)
		}
	}
}

func TestAgentRejectsUnknownVerbs(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"agents", "unknown", "assistant"}, "nu chat"},
		{[]string{"agent", "fix", "the", "build"}, "nu chat"},
	} {
		root := newRoot()
		root.SetArgs(tt.args)
		root.SilenceErrors = true
		if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "unknown agent verb") || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%v: got %v, want unknown verb with hint %q", tt.args, err, tt.want)
		}
	}
}

// Every noun takes its plural (DESIGN.md), also a noun inside another, such
// as nu agent skill. A noun is a command with verbs below it.
func TestNounsTakeThePlural(t *testing.T) {
	root := newRoot()
	nouns := 0
	var check func(parent *cobra.Command, path []string)
	check = func(parent *cobra.Command, path []string) {
		for _, c := range parent.Commands() {
			if !c.HasSubCommands() {
				continue
			}
			nouns++
			plural := c.Name() + "s"
			if !c.HasAlias(plural) {
				t.Errorf("%s %s has no alias %s", parent.CommandPath(), c.Name(), plural)
				continue
			}
			args := append(append([]string{}, path...), plural)
			got, _, err := root.Find(append(args, "list"))
			if err != nil {
				t.Errorf("nu %v list: %v", args, err)
			} else if got.Parent() != c || got.Name() != "list" {
				t.Errorf("nu %v list ran %q, want the list of %s", args, got.CommandPath(), c.Name())
			}
			check(c, append(append([]string{}, path...), c.Name()))
		}
	}
	check(root, nil)
	if nouns == 0 {
		t.Fatal("found no noun to check")
	}
}
