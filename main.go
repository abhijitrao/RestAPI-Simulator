// Command restsim is an offline REST API simulator for testing Android (POS) apps.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/abhijitrao/restapi-simulator/internal/api"
	"github.com/abhijitrao/restapi-simulator/internal/certs"
	"github.com/abhijitrao/restapi-simulator/internal/netinfo"
	"github.com/abhijitrao/restapi-simulator/internal/sim"
	"github.com/abhijitrao/restapi-simulator/internal/store"
	"github.com/abhijitrao/restapi-simulator/web"
)

// version is set at build time with -ldflags "-X main.version=..."
var version = "dev"

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		os.Exit(serve(os.Args[2:]))
	}
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("restsim", version)
		return
	}
	os.Exit(runUI(os.Args[1:]))
}

func runUI(args []string) int {
	fs := flag.NewFlagSet("restsim", flag.ExitOnError)
	uiAddr := fs.String("ui", "127.0.0.1:7000", "address of the management UI (keep it on localhost)")
	dataDir := fs.String("data", store.DefaultDir(), "folder for profile JSON files")
	noBrowser := fs.Bool("no-browser", false, "do not open the browser on start")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "RestSim %s - offline REST API simulator\n\nUsage:\n  restsim [flags]                     start the UI at http://localhost:7000\n  restsim serve --profile FILE [...]  run profiles without the UI (headless)\n\nFlags:\n", version)
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	st, err := store.New(*dataDir)
	if err != nil {
		log.Print(err)
		return 1
	}
	sims := sim.NewManager()
	certDir := filepath.Join(st.Dir(), "certs") // custom --data: keep everything in that folder
	if *dataDir == store.DefaultDir() {
		certDir = filepath.Join(filepath.Dir(st.Dir()), "certs") // next to profiles/
	}
	cm := setupCerts(certDir, sims)
	a := api.New(st, sims, version)
	a.Certs = cm

	ln, err := net.Listen("tcp", *uiAddr)
	if err != nil {
		url := uiURL(*uiAddr)
		log.Printf("Cannot open the UI on %s (%v). RestSim may already be running: opening %s", *uiAddr, err, url)
		if !*noBrowser {
			openBrowser(url)
		}
		return 1
	}
	url := uiURL(ln.Addr().String())
	addrs := netinfo.Detect()
	net := "none found"
	if len(addrs) > 0 {
		net = fmt.Sprintf("%s (%s, %s)", addrs[0].IP, map[string]string{"wifi": "Wi-Fi", "ethernet": "Ethernet"}[addrs[0].Kind], addrs[0].Interface)
	}
	fmt.Printf("RestSim %s\n  UI:        %s\n  Laptop IP: %s\n  Profiles:  %s\nPress Ctrl+C to quit.\n", version, url, net, st.Dir())
	srv := &http.Server{Handler: a.Handler(web.FS), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print(err)
		}
	}()
	if !*noBrowser {
		openBrowser(url)
	}
	waitForSignal()
	sims.StopAll()
	_ = srv.Close()
	return 0
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// serve runs profile files headless, for CI or a quick start without the UI.
func serve(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	var files multiFlag
	fs.Var(&files, "profile", "profile JSON file (repeat for more)")
	quiet := fs.Bool("quiet", false, "do not print each request")
	_ = fs.Parse(args)
	files = append(files, fs.Args()...)
	if len(files) == 0 {
		fmt.Fprintln(os.Stderr, "usage: restsim serve --profile FILE [--profile FILE ...]")
		return 2
	}
	sims := sim.NewManager()
	setupCerts(filepath.Join(filepath.Dir(store.DefaultDir()), "certs"), sims)
	if !*quiet {
		sims.OnLog = func(name string, e sim.LogEntry) {
			status := "ERR"
			if e.Status > 0 {
				status = fmt.Sprint(e.Status)
			}
			log.Printf("[%s] %s %s %s -> %s (%s, %d ms)", name, e.RemoteIP, e.Method, e.Path, status, e.Outcome, e.DurationMs)
		}
	}
	ip := netinfo.Primary(netinfo.Detect())
	failed := false
	for i, f := range files {
		p, err := store.ReadFile(f)
		if err != nil {
			log.Printf("%s: %v", f, err)
			failed = true
			continue
		}
		if p.ID == "" {
			p.ID = fmt.Sprintf("profile%d", i+1)
		}
		if err := p.Validate(); err != nil {
			log.Printf("%s: %v", f, err)
			failed = true
			continue
		}
		s, _ := sims.Ensure(p)
		if err := s.Start(); err != nil {
			log.Printf("%s: %v", p.Name, err)
			failed = true
			continue
		}
		fmt.Printf("%s: http://%s:%d%s\n", p.Name, ip, p.Port, p.BasePath)
	}
	if failed {
		sims.StopAll()
		return 1
	}
	waitForSignal()
	sims.StopAll()
	return 0
}

// setupCerts loads or creates the local CA used by HTTPS profiles.
func setupCerts(dir string, sims *sim.Manager) *certs.Manager {
	cm, err := certs.New(dir, func() []string {
		var ips []string
		for _, a := range netinfo.Detect() {
			ips = append(ips, a.IP)
		}
		return ips
	})
	if err != nil {
		log.Printf("HTTPS is not available: %v", err)
		return nil
	}
	sims.TLS = cm.TLSConfig
	sims.CA = cm.CAPEM
	return cm
}

func uiURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "127.0.0.1" {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port) + "/"
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func waitForSignal() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
	fmt.Println("\nStopping...")
}
