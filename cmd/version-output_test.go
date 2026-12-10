// Copyright (c) 2015-2026 MinIO, Inc.
//
// This file is part of MinIO Object Storage stack
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>.

package cmd

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/minio/cli"
	"github.com/minio/minio/internal/color"
)

// versionWriteCounter keeps what is written and counts the Write calls.
type versionWriteCounter struct {
	bytes.Buffer
	writes int
}

func (w *versionWriteCounter) Write(p []byte) (int, error) {
	w.writes++
	return w.Buffer.Write(p)
}

// oldVersionBanner is what --version printed before it became one line,
// built the way it was.
func oldVersionBanner(name string) string {
	banner := &strings.Builder{}
	fmt.Fprintln(banner, color.Bold("%s version %s (commit-id=%s)", name, ReleaseTag, CommitID))
	fmt.Fprintln(banner, color.Blue("Runtime:")+color.Bold(" %s %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH))
	fmt.Fprintln(banner, color.Blue("License:")+color.Bold(" GNU AGPLv3 - https://www.gnu.org/licenses/agpl-3.0.html"))
	fmt.Fprintln(banner, color.Blue("Copyright:")+color.Bold(" 2015-%s MinIO, Inc.", CopyrightYear))
	return banner.String()
}

func TestVersionOutput(t *testing.T) {
	oneLine := color.Bold("minio version %s (commit-id=%s); %s %s/%s", ReleaseTag, CommitID,
		runtime.Version(), runtime.GOOS, runtime.GOARCH) + "\n"
	twoLines := color.Bold("minio version %s (commit-id=%s)", ReleaseTag, CommitID) + "\n" +
		color.Blue("Runtime:") + color.Bold(" %s %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH) + "\n"
	copyright := color.Blue("License:") + color.Bold(" GNU AGPLv3 - https://www.gnu.org/licenses/agpl-3.0.html") + "\n" +
		color.Blue("Copyright:") + color.Bold(" 2015-%s MinIO, Inc.", CopyrightYear) + "\n"

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"version", []string{"--version"}, oneLine},
		{"v", []string{"-v"}, oneLine},
		{"version then copyright", []string{"--version", "--copyright"}, oneLine + copyright},
		{"copyright then v", []string{"--copyright", "-v"}, oneLine + copyright},
		{"vv", []string{"-vv"}, twoLines},
		{"vvv", []string{"-vvv"}, twoLines + copyright},
		{"vv copyright", []string{"-vv", "--copyright"}, twoLines + copyright},
		{"vvv is the old --version", []string{"-vvv"}, oldVersionBanner("minio")},
		{"copyright alone", []string{"--copyright"}, copyright},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newApp("minio")
			out := &versionWriteCounter{}
			app.Writer = out
			if err := app.Run(append([]string{"minio"}, tc.args...)); err != nil {
				t.Fatalf("minio %v: %v", tc.args, err)
			}
			if got := out.String(); got != tc.want {
				t.Fatalf("minio %v printed\n%q\nwant\n%q", tc.args, got, tc.want)
			}
			// One write: a reader that stops after the first line leaves the
			// writer nothing more to write into a closed pipe.
			if out.writes != 1 {
				t.Fatalf("minio %v wrote %d times, want 1", tc.args, out.writes)
			}
		})
	}
}

// TestVersionFlagsWithArguments: an unknown sub-command, an empty one
// included, reaches CommandNotFound, and a version flag (-v and --version
// included) with a sub-command or argument is refused before the
// sub-command runs (fork notes 126, 128). CommandNotFound and the server
// command are replaced by recorders, so that neither exits the test nor
// starts a server.
func TestVersionFlagsWithArguments(t *testing.T) {
	refusal := func(arg string) string {
		return "‘" + arg + "’: -v, -vv, -vvv and --copyright take no sub-command or argument\n\n"
	}
	for _, tc := range []struct {
		name         string
		args         []string
		wantNotFound bool   // CommandNotFound is called
		notFound     string // with this command
		wantErr      bool   // Run returns an error (the Before check)
	}{
		{"unknown sub-command", []string{"bogus"}, true, "bogus", false},
		{"mistyped sub-command", []string{"servr", "/data"}, true, "servr", false},
		{"help as a word", []string{"help"}, true, "help", false},
		{"empty sub-command", []string{""}, true, "", false},
		{"no arguments", []string{}, false, "", false},
		{"vv with unknown", []string{"-vv", "bogus"}, false, "", true},
		{"vvv with unknown", []string{"-vvv", "bogus"}, false, "", true},
		{"copyright with unknown", []string{"--copyright", "bogus"}, false, "", true},
		{"vv with empty", []string{"-vv", ""}, false, "", true},
		{"vv with server", []string{"-vv", "server", "/data"}, false, "", true},
		{"vvv with server", []string{"-vvv", "server", "/data"}, false, "", true},
		{"copyright with server", []string{"--copyright", "server", "/data"}, false, "", true},
		{"v with server", []string{"-v", "server", "/data"}, false, "", true},
		{"version with unknown", []string{"--version", "bogus"}, false, "", true},
		{"v and vv with server", []string{"-v", "-vv", "server", "/data"}, false, "", true},
		{"v and copyright with server", []string{"-v", "--copyright", "server", "/data"}, false, "", true},
		{"v and vvv with unknown", []string{"-v", "-vvv", "bogus"}, false, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newApp("minio")
			out := &versionWriteCounter{}
			app.Writer = out
			help := &bytes.Buffer{}
			app.HelpWriter = help
			notFoundCalled, notFound := false, ""
			app.CommandNotFound = func(_ *cli.Context, command string) { notFoundCalled, notFound = true, command }
			serverRan := false
			for i := range app.Commands {
				if app.Commands[i].Name == "server" {
					app.Commands[i].Action = func(*cli.Context) error { serverRan = true; return nil }
				}
			}
			err := app.Run(append([]string{"minio"}, tc.args...))
			if (err != nil) != tc.wantErr {
				t.Fatalf("minio %q: error %v, want error %v", tc.args, err, tc.wantErr)
			}
			if notFoundCalled != tc.wantNotFound || notFound != tc.notFound {
				t.Fatalf("minio %q: CommandNotFound called %v with %q, want %v with %q",
					tc.args, notFoundCalled, notFound, tc.wantNotFound, tc.notFound)
			}
			if serverRan {
				t.Fatalf("minio %q: the server command ran", tc.args)
			}
			// A refusal prints only itself; nothing else prints a version.
			want := ""
			if tc.wantErr {
				want = refusal(firstOperand(tc.args))
			}
			if got := out.String(); got != want {
				t.Fatalf("minio %q printed\n%q\nwant\n%q", tc.args, got, want)
			}
			// Without arguments the help is printed, with its VERSION section.
			if len(tc.args) == 0 && !strings.Contains(help.String(), "VERSION:") {
				t.Fatalf("minio: help without VERSION:\n%s", help.String())
			}
		})
	}
}

// firstOperand is the first argument that is not a flag: what the refusal
// names.
func firstOperand(args []string) string {
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			return arg
		}
	}
	return ""
}
