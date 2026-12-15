package main

import (
	"bytes"
	"flag"
	"strings"
	"testing"
)

func TestEveryRoutableSubcommandHasHelp(t *testing.T) {
	if len(commandOrder) != len(commandHelp) {
		t.Fatalf("command order has %d entries, help registry has %d", len(commandOrder), len(commandHelp))
	}
	seen := make(map[string]bool, len(commandOrder))
	for _, command := range commandOrder {
		if seen[command] {
			t.Fatalf("duplicate command %q", command)
		}
		seen[command] = true
		selected, operands := selectCommand([]string{command, "--help"})
		if selected != command || len(operands) != 1 || operands[0] != "--help" {
			t.Fatalf("%s route = %q %v", command, selected, operands)
		}
		var output bytes.Buffer
		if !writeCommandHelp(&output, command) {
			t.Fatalf("%s has no help", command)
		}
		if !strings.HasPrefix(output.String(), "Usage: arise "+command) {
			t.Fatalf("%s help = %q", command, output.String())
		}
	}
}

func TestHelpRequestContractIsExactAndAdversarial(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		if !isHelpRequest(args) {
			t.Errorf("%v was not recognized", args)
		}
	}
	for _, args := range [][]string{nil, {"--help", "extra"}, {"--HELP"}, {""}} {
		if isHelpRequest(args) {
			t.Errorf("%v was accepted", args)
		}
	}
	if writeCommandHelp(&bytes.Buffer{}, "not-a-command") {
		t.Fatal("unknown command has help")
	}
}

func TestExternalToolNamesAreNotAriseRoutes(t *testing.T) {
	for _, command := range []string{"equery", "portageq", "qlist", "q", "eix", "emerge"} {
		if knownCommand(command) {
			t.Errorf("external tool name %q remains an Arise route", command)
		}
	}
}

func TestUpdateIsNotASubcommand(t *testing.T) {
	if knownCommand("update") {
		t.Fatal("removed update subcommand remains routable")
	}
	command, operands := selectCommand([]string{"update"})
	if command != "install" || len(operands) != 1 || operands[0] != "update" {
		t.Fatalf("bare update route = %q %v", command, operands)
	}
	var output bytes.Buffer
	writeUsage(&output, flag.CommandLine)
	if strings.Contains(output.String(), "\n  update ") {
		t.Fatalf("removed update subcommand remains advertised:\n%s", output.String())
	}
}

func TestHelpExamplesCoverCommands(t *testing.T) {
	for _, name := range commandOrder {
		var out bytes.Buffer
		if !writeCommandHelp(&out, name) || len(commandExamples[name]) == 0 {
			t.Fatal("missing examples", name)
		}
		for _, line := range commandExamples[name] {
			if !strings.Contains(out.String(), line) || strings.ContainsAny(line, "\n\r") || !strings.Contains(" "+line+" ", " "+name+" ") {
				t.Fatalf("%s example %q", name, line)
			}
		}
	}
}
