package main

import (
	"flag"
	"testing"
)

func TestEnvVarSetsFlag(t *testing.T) {
	expectSetting(t, "from env")
}

func TestFlagWinsOverEnvVar(t *testing.T) {
	expectSetting(t, "from flag", "--log-color=from flag")
}

func TestInvalidEnvVarIsAnError(t *testing.T) {
	t.Setenv("MAX_CALLS", "many")
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	flags.Int("max-calls", 1, "")
	if err := setFromEnv(flags); err == nil {
		t.Error("got no error")
	}
}

func expectSetting(t *testing.T, want string, args ...string) {
	t.Helper()
	t.Setenv("LOG_COLOR", "from env")
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	got := flags.String("log-color", "", "")
	if err := setFromEnv(flags); err != nil {
		t.Fatal(err)
	}
	if err := flags.Parse(args); err != nil {
		t.Fatal(err)
	}
	if *got != want {
		t.Errorf("got %q, want %q", *got, want)
	}
}
