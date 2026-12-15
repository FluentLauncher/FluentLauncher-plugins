// Command fl-plugin is a standalone developer CLI for scaffolding, validating,
// packaging, and interactively debugging third-party FluentLauncher plugins.
package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"archive/zip"
)

const (
	maxPackageEntries = 512
	maxPackageFile    = 30 << 20
	maxPackageBytes   = 100 << 20
)

var (
	validIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{1,63}$`)
	validVer  = regexp.MustCompile(`^\d+\.\d+\.\d+([-.][a-zA-Z0-9.]+)?$`)
)

type manifest struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Version           string `json:"version"`
	ProtocolVersion   int    `json:"protocolVersion"`
	Executable        string `json:"executable"`
	Icon              string `json:"icon,omitempty"`
	Keywords             []string `json:"keywords"`
	HostServices         []string `json:"hostServices,omitempty"`
	RequiredHostServices []struct {
		Name    string `json:"name"`
		Version int    `json:"version"`
	} `json:"requiredHostServices,omitempty"`
	Description       string `json:"description"`
	BackgroundStartup bool   `json:"backgroundStartup,omitempty"`
	SettingsView      string `json:"settingsView,omitempty"`
	SettingsCommand   string `json:"settingsCommand,omitempty"`
	Settings          []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	} `json:"settings,omitempty"`
	Commands []struct {
		ID         string `json:"id"`
		Title      string `json:"title"`
		Scope      string `json:"scope"`
		Activation string `json:"activation"`
		Query      string `json:"query,omitempty"`
	} `json:"commands,omitempty"`
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "init":
		err = cmdInit(os.Args[2:])
	case "check":
		err = cmdCheck(os.Args[2:])
	case "pack":
		err = cmdPack(os.Args[2:])
	case "dev":
		err = cmdDev(os.Args[2:])
	case "-h", "--help", "help":
		usage()
		return
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "fl-plugin: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`fl-plugin - FluentLauncher plugin developer CLI

Usage:
  fl-plugin init  [-id vendor.myplugin] [-name "My Plugin"] [-keyword myp] <dir>
  fl-plugin check <plugin-dir>
  fl-plugin pack  [-out dist/plugin.zip] <plugin-dir>
  fl-plugin dev   [-locale zh-Hans] <plugin.exe>`)
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	id := fs.String("id", "vendor.myplugin", "plugin ID (e.g. vendor.myplugin)")
	name := fs.String("name", "My Plugin", "display name")
	keyword := fs.String("keyword", "myp", "trigger keyword")
	sdkVer := fs.String("sdk", "v0.2.0", "FluentLauncher SDK version")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: fl-plugin init [flags] <dir>")
	}
	if !validIDRe.MatchString(*id) {
		return fmt.Errorf("invalid plugin id %q", *id)
	}
	dir := fs.Arg(0)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	exeName := filepath.Base(dir) + ".exe"
	goMod := fmt.Sprintf("module example.com/%s\n\ngo 1.24\n\nrequire github.com/FluentLauncher/FluentLauncher-plugins/sdk %s\n", filepath.Base(dir), *sdkVer)
	manifestJSON := fmt.Sprintf(`{
  "id": %q,
  "name": %q,
  "version": "1.0.0",
  "protocolVersion": 1,
  "executable": %q,
  "keywords": [%q],
  "permissions": [],
  "hostServices": [
    "ui.notify",
    "settings.get",
    "settings.set"
  ],
  "description": "A FluentLauncher plugin."
}
`, *id, *name, exeName, *keyword)
	mainGo := `package main

import (
	"context"
	"log"
	"strings"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type handler struct{}

func (handler) Query(ctx context.Context, q pluginsdk.Query) ([]pluginsdk.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(q.Text)
	if text == "" {
		text = "Hello from FluentLauncher plugin"
	}
	return []pluginsdk.Result{{
		ID:       "item",
		Title:    text,
		Subtitle: "Press Enter to copy",
		Actions:  []pluginsdk.Action{{ID: "copy", Title: "Copy", Kind: pluginsdk.KindCopyText, Value: text}},
	}}, nil
}

func (handler) Execute(context.Context, pluginsdk.ExecuteRequest) error { return nil }

func main() {
	if err := pluginsdk.ServeFromManifest(handler{}); err != nil {
		log.Fatal(err)
	}
}
`
	files := map[string]string{
		"go.mod":      goMod,
		"plugin.json": manifestJSON,
		"main.go":     mainGo,
	}
	for rel, content := range files {
		p := filepath.Join(dir, rel)
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("file already exists: %s", p)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("Initialized plugin %s in %s\n", *id, dir)
	return nil
}

func validateDir(dir string) (manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return manifest{}, fmt.Errorf("read plugin.json: %w", err)
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return manifest{}, fmt.Errorf("parse plugin.json: %w", err)
	}
	if !validIDRe.MatchString(m.ID) {
		return manifest{}, fmt.Errorf("invalid id %q", m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return manifest{}, errors.New("name is required")
	}
	if !validVer.MatchString(m.Version) {
		return manifest{}, fmt.Errorf("invalid version %q (expected semver like 1.0.0)", m.Version)
	}
	if m.ProtocolVersion != 1 {
		return manifest{}, fmt.Errorf("unsupported protocolVersion %d (expected 1)", m.ProtocolVersion)
	}
	if m.Executable == "" || strings.ContainsAny(m.Executable, `\/`) || !strings.HasSuffix(strings.ToLower(m.Executable), ".exe") {
		return manifest{}, fmt.Errorf("invalid executable %q (must be a top-level .exe filename)", m.Executable)
	}
	if len(m.Settings) > 60 {
		return manifest{}, fmt.Errorf("too many static settings (%d > 60); consider settingsView", len(m.Settings))
	}
	cmdIDs := map[string]string{}
	for _, c := range m.Commands {
		if c.ID == "" || c.Title == "" {
			return manifest{}, errors.New("command requires non-empty id and title")
		}
		if c.Scope != "global" && c.Scope != "search" {
			return manifest{}, fmt.Errorf("command %q has invalid scope %q", c.ID, c.Scope)
		}
		if c.Activation != "showQuery" && c.Activation != "invoke" {
			return manifest{}, fmt.Errorf("command %q has invalid activation %q", c.ID, c.Activation)
		}
		cmdIDs[c.ID] = c.Activation
	}
	if m.SettingsCommand != "" && cmdIDs[m.SettingsCommand] != "invoke" {
		return manifest{}, fmt.Errorf("settingsCommand %q must reference an invoke command", m.SettingsCommand)
	}
	if m.Icon != "" {
		iconPath := filepath.Join(dir, filepath.FromSlash(m.Icon))
		if _, err := os.Stat(iconPath); err != nil {
			return manifest{}, fmt.Errorf("declared icon not found: %s", m.Icon)
		}
	}
	return m, nil
}

func cmdCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: fl-plugin check <plugin-dir>")
	}
	dir := fs.Arg(0)
	m, err := validateDir(dir)
	if err != nil {
		return err
	}
	exePath := filepath.Join(dir, m.Executable)
	if _, err := os.Stat(exePath); err != nil {
		fmt.Printf("Manifest OK (%s v%s) — note: executable %s not built yet\n", m.ID, m.Version, m.Executable)
		return nil
	}
	fmt.Printf("Plugin OK: %s v%s (%s)\n", m.ID, m.Version, m.Executable)
	return nil
}

func cmdPack(args []string) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	outPath := fs.String("out", "", "output zip path (default <id>-<version>.zip)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: fl-plugin pack [-out file.zip] <plugin-dir>")
	}
	dir := fs.Arg(0)
	m, err := validateDir(dir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, m.Executable)); err != nil {
		return fmt.Errorf("executable %q not found in %s (build it first)", m.Executable, dir)
	}
	zipDest := *outPath
	if zipDest == "" {
		zipDest = fmt.Sprintf("%s-%s.zip", m.ID, m.Version)
	}
	if err := os.MkdirAll(filepath.Dir(zipDest), 0o755); err != nil && filepath.Dir(zipDest) != "." {
		return err
	}
	f, err := os.Create(zipDest)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	var entries int
	var total int64
	walkErr := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return fmt.Errorf("symlinks are not allowed in plugin packages: %s", path)
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == "." {
			return err
		}
		lower := strings.ToLower(rel)
		// Skip Go source / VCS / build artifacts unless they are runtime assets.
		if d.IsDir() {
			if rel == ".git" || rel == "dist" || rel == "build" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(lower, ".go") || lower == "go.mod" || lower == "go.sum" || strings.HasSuffix(lower, ".zip") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entries++
		if entries > maxPackageEntries {
			return fmt.Errorf("package exceeds %d entries", maxPackageEntries)
		}
		if info.Size() > maxPackageFile {
			return fmt.Errorf("file %s exceeds %d bytes", rel, maxPackageFile)
		}
		total += info.Size()
		if total > maxPackageBytes {
			return fmt.Errorf("package exceeds %d bytes total", maxPackageBytes)
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(w, in)
		return err
	})
	closeZipErr := zw.Close()
	closeFileErr := f.Close()
	if walkErr != nil {
		_ = os.Remove(zipDest)
		return walkErr
	}
	if closeZipErr != nil {
		return closeZipErr
	}
	if closeFileErr != nil {
		return closeFileErr
	}
	fmt.Printf("Packed %s (%d files, %d bytes) -> %s\n", m.ID, entries, total, zipDest)
	return nil
}

// cmdDev launches a plugin executable with a local mock host over framed
// JSON-RPC 2.0 so developers can test initialize, query, execute, and views
// interactively from a terminal.
func cmdDev(args []string) error {
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	locale := fs.String("locale", "zh-Hans", "mock host locale")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: fl-plugin dev [-locale zh-Hans] <plugin.exe>")
	}
	exe := fs.Arg(0)
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	reader := bufio.NewReader(stdout)
	seq := 0
	call := func(method string, params any) (json.RawMessage, error) {
		seq++
		req := map[string]any{"jsonrpc": "2.0", "id": fmt.Sprintf("dev:%d", seq), "method": method}
		if params != nil {
			req["params"] = params
		}
		if err := writeFrame(stdin, req); err != nil {
			return nil, err
		}
		for {
			raw, err := readFrame(reader)
			if err != nil {
				return nil, err
			}
			var msg struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(raw, &msg); err != nil {
				return nil, err
			}
			if msg.Method != "" {
				// Answer plugin->host mock calls with minimal success payload.
				fmt.Printf("[host-call] %s\n", msg.Method)
				resp := map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}}
				if msg.Method == "host.settings.get" {
					resp["result"] = map[string]any{"values": map[string]any{}}
				} else if msg.Method == "host.secrets.get" {
					resp["result"] = map[string]any{"value": "", "found": false}
				}
				_ = writeFrame(stdin, resp)
				continue
			}
			if msg.Error != nil {
				return nil, fmt.Errorf("rpc error %d: %s", msg.Error.Code, msg.Error.Message)
			}
			return msg.Result, nil
		}
	}

	initRaw, err := call("initialize", nil)
	if err != nil {
		return fmt.Errorf("initialize failed: %w", err)
	}
	fmt.Printf("initialize => %s\n", initRaw)
	if strings.Contains(string(initRaw), `"hostServices.v1"`) {
		tmp := os.TempDir()
		_, err = call("configureHost", map[string]any{
			"apiVersion":  1,
			"hostVersion": "dev-cli",
			"locale":      *locale,
			"dataDir":     filepath.Join(tmp, "fl-plugin-dev-data"),
			"cacheDir":    filepath.Join(tmp, "fl-plugin-dev-cache"),
			"services": []map[string]any{
				{"name": "ui.notify", "version": 1},
				{"name": "settings.get", "version": 1},
				{"name": "settings.set", "version": 1},
				{"name": "secrets.get", "version": 1},
				{"name": "secrets.set", "version": 1},
				{"name": "secrets.delete", "version": 1},
				{"name": "clipboard.readText", "version": 1},
				{"name": "clipboard.writeText", "version": 1},
			},
		})
		if err != nil {
			return fmt.Errorf("configureHost failed: %w", err)
		}
	}

	fmt.Println("Interactive mock host ready. Commands: query <text> | cmd <id> | open <viewId> | locale <tag> | ping | quit")
	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("fl-dev> ")
		if !scanner.Scan() {
			return nil
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		verb, rest, _ := strings.Cut(line, " ")
		started := time.Now()
		var out json.RawMessage
		switch verb {
		case "quit", "exit":
			return nil
		case "ping":
			out, err = call("ping", nil)
		case "query", "q":
			out, err = call("query", map[string]any{"text": rest, "maxResults": 10, "queryVersion": seq})
		case "cmd":
			out, err = call("executeCommand", map[string]any{"commandId": strings.TrimSpace(rest)})
		case "open":
			out, err = call("openView", map[string]any{"sessionId": "dev-1", "viewId": strings.TrimSpace(rest)})
		case "locale":
			out, err = call("localeChanged", map[string]any{"locale": strings.TrimSpace(rest)})
		default:
			fmt.Println("Unknown command. Try: query <text> | cmd <id> | open <viewId> | locale <tag> | ping | quit")
			continue
		}
		if err != nil {
			fmt.Printf("ERR (%s): %v\n", time.Since(started).Round(time.Millisecond), err)
		} else {
			fmt.Printf("OK (%s): %s\n", time.Since(started).Round(time.Millisecond), out)
		}
	}
}

func writeFrame(w io.Writer, msg any) error {
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	frame := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(payload)))
	copy(frame[4:], payload)
	_, err = w.Write(frame)
	return err
}

func readFrame(r io.Reader) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > 4<<20 {
		return nil, fmt.Errorf("invalid frame length: %d", n)
	}
	buf := make([]byte, n)
	_, err := io.ReadFull(r, buf)
	return buf, err
}
