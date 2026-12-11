package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"nettools/internal/api"
	"nettools/internal/db"

	"gorm.io/gorm"
)

const cliUsage = `NetTools — modes sans interface graphique

  NetTools.exe --headless [--data-dir DIR] [--listen 127.0.0.1] [--port 8742]
      Démarre le moteur NetTools et l'API REST/MCP sans fenêtre (service).

  NetTools.exe --create-api-key NOM [--scopes admin|operator|read|scope1,scope2]
               [--groups id1,id2] [--expires-days N] [--data-dir DIR]
      Crée une clé API et l'affiche une seule fois.

  NetTools.exe --mcp-stdio [--url http://127.0.0.1:8742]
      Passerelle MCP stdio vers l'API (clé dans la variable NETTOOLS_API_KEY),
      pour les clients MCP qui lancent un processus local.
`

// runCLI handles the command-line modes. It returns false to start the GUI.
func runCLI(args []string) bool {
	if len(args) == 0 {
		return false
	}
	fs := flag.NewFlagSet("NetTools", flag.ContinueOnError)
	headless := fs.Bool("headless", false, "")
	createKey := fs.String("create-api-key", "", "")
	mcpStdio := fs.Bool("mcp-stdio", false, "")
	dataDir := fs.String("data-dir", "", "")
	listen := fs.String("listen", "", "")
	port := fs.Int("port", 0, "")
	scopes := fs.String("scopes", "read", "")
	groups := fs.String("groups", "", "")
	expires := fs.Int("expires-days", 0, "")
	url := fs.String("url", "http://127.0.0.1:8742", "")
	help := fs.Bool("help", false, "")
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		// Unknown arguments (e.g. passed by Windows shell integration) start the GUI.
		return false
	}
	if *mcpStdio {
		os.Exit(runMCPStdio(*url, os.Getenv("NETTOOLS_API_KEY"), os.Stdin, os.Stdout))
	}
	if !*headless && *createKey == "" && !*help {
		return false
	}
	attachConsole()
	dir := *dataDir
	if dir == "" {
		dir = defaultDataDir()
	}
	switch {
	case *help:
		fmt.Print(cliUsage)
		os.Exit(0)
	case *createKey != "":
		os.Exit(cliCreateKey(dir, *createKey, *scopes, *groups, *expires))
	case *headless:
		os.Exit(runHeadless(dir, *listen, *port))
	}
	return false
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func cliCreateKey(dataDir, name, scopes, groups string, expires int) int {
	if err := db.Init(dataDir); err != nil {
		fmt.Fprintln(os.Stderr, "base de données:", err)
		return 1
	}
	store := api.NewKeyStore(func() *gorm.DB { return db.DB })
	created, err := store.Create(api.CreateKeyRequest{Name: name, Scopes: splitList(scopes), AllowedGroups: splitList(groups), ExpiresInDays: expires})
	if err != nil {
		fmt.Fprintln(os.Stderr, "création de la clé:", err)
		return 1
	}
	fmt.Printf("Clé API créée : %s (%s)\nScopes : %s\n\n%s\n\nConservez-la : elle ne sera plus affichée.\n",
		created.Info.Name, created.Info.Prefix, strings.Join(created.Info.Scopes, ", "), created.Key)
	return 0
}

func runHeadless(dataDir, listen string, port int) int {
	app := NewApp()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := app.initCore(ctx, dataDir); err != nil {
		fmt.Fprintln(os.Stderr, "initialisation:", err)
		return 1
	}
	cfg := app.apiRt.cfg
	cfg.Enabled = true
	if listen != "" {
		cfg.ListenAddress = listen
	}
	if port != 0 {
		cfg.Port = port
	}
	app.apiRt.cfg = cfg
	if err := app.apiRt.srv.Start(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "serveur API:", err)
		app.shutdown(ctx)
		return 1
	}
	st := app.apiRt.srv.Status()
	fmt.Printf("NetTools %s — API à l'écoute sur %s\nDocumentation : %s\nMCP : %s\nCtrl+C pour arrêter.\n", appVersion(), st.BaseURL, st.DocsURL, st.MCPURL)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	fmt.Println("Arrêt de NetTools…")
	app.StopAllTasks()
	app.shutdown(ctx)
	return 0
}

// runMCPStdio relays newline-delimited JSON-RPC messages from stdin to the
// HTTP MCP endpoint, writing responses to stdout.
func runMCPStdio(baseURL, key string, in io.Reader, out io.Writer) int {
	if key == "" {
		fmt.Fprintln(os.Stderr, "NETTOOLS_API_KEY est requis pour --mcp-stdio")
		return 2
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/mcp"
	client := &http.Client{Timeout: 150 * time.Second}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	w := bufio.NewWriter(out)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		req, _ := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(line))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := client.Do(req)
		var body []byte
		if err == nil {
			body, err = io.ReadAll(resp.Body)
			resp.Body.Close()
			if err == nil && resp.StatusCode == http.StatusAccepted {
				continue // notification
			}
			if err == nil && resp.StatusCode >= 400 && !json.Valid(body) {
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			} else if err == nil && resp.StatusCode >= 400 {
				// REST error envelope (e.g. invalid key): convert to JSON-RPC.
				var e struct {
					Error struct{ Message string } `json:"error"`
				}
				_ = json.Unmarshal(body, &e)
				err = fmt.Errorf("HTTP %d: %s", resp.StatusCode, e.Error.Message)
			}
		}
		if err != nil {
			var msg struct {
				ID json.RawMessage `json:"id"`
			}
			_ = json.Unmarshal(line, &msg)
			if len(msg.ID) == 0 {
				continue
			}
			body, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32000, "message": "NetTools API: " + err.Error()}})
		}
		w.Write(bytes.TrimSpace(body))
		w.WriteByte('\n')
		w.Flush()
	}
	return 0
}
