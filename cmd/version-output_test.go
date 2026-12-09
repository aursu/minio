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

// TestVersionFlagsWithArguments: an unknown sub-command reaches
// CommandNotFound, as before -vv and -vvv existed, and -vv, -vvv or
// --copyright with a sub-command is refused before the sub-command runs
// (fork note 126). CommandNotFound and the server command are replaced by
// recorders, so that neither exits the test nor starts a server.
func TestVersionFlagsWithArguments(t *testing.T) {
	for _, tc := range []struct {
		name         string
		args         []string
		wantNotFound string // the command CommandNotFound is called with
		wantErr      bool   // Run returns an error (the Before check)
	}{
		{"unknown sub-command", []string{"bogus"}, "bogus", false},
		{"mistyped sub-command", []string{"servr", "/data"}, "servr", false},
		{"help as a word", []string{"help"}, "help", false},
		{"vv with unknown", []string{"-vv", "bogus"}, "", true},
		{"copyright with unknown", []string{"--copyright", "bogus"}, "", true},
		{"vv with server", []string{"-vv", "server", "/data"}, "", true},
		{"vvv with server", []string{"-vvv", "server", "/data"}, "", true},
		{"copyright with server", []string{"--copyright", "server", "/data"}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newApp("minio")
			out := &versionWriteCounter{}
			app.Writer = out
			notFound := ""
			app.CommandNotFound = func(_ *cli.Context, command string) { notFound = command }
			serverRan := false
			for i := range app.Commands {
				if app.Commands[i].Name == "server" {
					app.Commands[i].Action = func(*cli.Context) error { serverRan = true; return nil }
				}
			}
			err := app.Run(append([]string{"minio"}, tc.args...))
			if (err != nil) != tc.wantErr {
				t.Fatalf("minio %v: error %v, want error %v", tc.args, err, tc.wantErr)
			}
			if notFound != tc.wantNotFound {
				t.Fatalf("minio %v: CommandNotFound(%q), want %q", tc.args, notFound, tc.wantNotFound)
			}
			if serverRan {
				t.Fatalf("minio %v: the server command ran", tc.args)
			}
		})
	}
}
