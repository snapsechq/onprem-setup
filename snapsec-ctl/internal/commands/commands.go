package commands

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/snapsechq/onprem-setup/snapsec-ctl/internal/client"
	"github.com/snapsechq/onprem-setup/snapsec-ctl/internal/config"
)

const systemdUnitPath = "/etc/systemd/system/snapsec-ctl.service"

func Install(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	token := fs.String("deployment-token", cfg.DeploymentToken, "Instance deployment token")
	adminURL := fs.String("admin-url", cfg.AdminURL, "Snapsec Admin URL")
	channel := fs.String("channel", cfg.Channel, "Release channel (stable or rc)")
	version := fs.String("version", "", "Target release version (optional)")
	installDir := fs.String("install-dir", cfg.InstallDir, "Installation directory")
	noDaemon := fs.Bool("no-daemon", false, "Skip registering systemd heartbeat daemon")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(*token) == "" {
		return errors.New("--deployment-token is required")
	}

	cfg.DeploymentToken = strings.TrimSpace(*token)
	cfg.AdminURL = strings.TrimSpace(*adminURL)
	cfg.Channel = strings.TrimSpace(*channel)
	cfg.InstallDir = strings.TrimSpace(*installDir)

	if err := deployBundle(cfg, *version, false); err != nil {
		return err
	}

	if err := config.Save(cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	if !*noDaemon {
		if err := installDaemonService(); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to register systemd daemon: %v\n", err)
		}
	}

	fmt.Printf("Snapsec on-prem %s installed in %s\n", cfg.InstalledVersion, cfg.InstallDir)
	return nil
}

func Enroll(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	fs := flag.NewFlagSet("enroll", flag.ContinueOnError)
	token := fs.String("deployment-token", cfg.DeploymentToken, "Instance deployment token")
	adminURL := fs.String("admin-url", cfg.AdminURL, "Snapsec Admin URL")
	channel := fs.String("channel", cfg.Channel, "Release channel (stable or rc)")
	installDir := fs.String("install-dir", cfg.InstallDir, "Existing installation directory")
	noDaemon := fs.Bool("no-daemon", false, "Skip registering systemd heartbeat daemon")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(*token) == "" {
		return errors.New("--deployment-token is required")
	}

	cfg.DeploymentToken = strings.TrimSpace(*token)
	cfg.AdminURL = strings.TrimSpace(*adminURL)
	cfg.Channel = strings.TrimSpace(*channel)
	cfg.InstallDir = strings.TrimSpace(*installDir)

	c := client.New(cfg.AdminURL, cfg.DeploymentToken)
	resp, err := c.SendHeartbeat(buildHeartbeatMeta(cfg))
	if err != nil {
		return fmt.Errorf("failed to enroll instance with admin service: %w", err)
	}

	if err := config.Save(cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	if !*noDaemon {
		if err := installDaemonService(); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to register systemd daemon: %v\n", err)
		}
	}

	fmt.Printf("Instance enrolled (instanceId=%s, licenseStatus=%s)\n", resp.InstanceID, resp.LicenseStatus)
	return nil
}

func Upgrade(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	token := fs.String("deployment-token", cfg.DeploymentToken, "Instance deployment token")
	adminURL := fs.String("admin-url", cfg.AdminURL, "Snapsec Admin URL")
	channel := fs.String("channel", cfg.Channel, "Release channel (stable or rc)")
	version := fs.String("version", "", "Target release version (optional)")
	installDir := fs.String("install-dir", cfg.InstallDir, "Installation directory")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(*token) == "" {
		return errors.New("no deployment token configured; run 'snapsec-ctl install --deployment-token <token>' first")
	}

	cfg.DeploymentToken = strings.TrimSpace(*token)
	cfg.AdminURL = strings.TrimSpace(*adminURL)
	cfg.Channel = strings.TrimSpace(*channel)
	cfg.InstallDir = strings.TrimSpace(*installDir)

	if err := deployBundle(cfg, *version, true); err != nil {
		return err
	}

	if err := config.Save(cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Printf("Snapsec on-prem upgraded to %s in %s\n", cfg.InstalledVersion, cfg.InstallDir)
	return nil
}

func Uninstall(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	installDir := fs.String("install-dir", cfg.InstallDir, "Installation directory")
	purge := fs.Bool("purge", false, "Remove volumes, installation directory, and snapsec-ctl config")
	if err := fs.Parse(args); err != nil {
		return err
	}

	uninstallDaemonService()

	composeFile := filepath.Join(*installDir, "docker-compose.yaml")
	if _, err := os.Stat(composeFile); err == nil {
		downArgs := []string{"compose", "-f", composeFile, "down"}
		if *purge {
			downArgs = append(downArgs, "-v")
		}
		if err := runCmd(*installDir, "docker", downArgs...); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: docker compose down failed: %v\n", err)
		}
	}

	if *purge {
		if err := os.RemoveAll(*installDir); err != nil {
			return fmt.Errorf("failed to remove %s: %w", *installDir, err)
		}
	}

	if err := config.Remove(); err != nil {
		return fmt.Errorf("failed to remove config: %w", err)
	}

	removeSelfBinary()

	fmt.Println("Snapsec on-prem uninstalled.")
	return nil
}

func Daemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	interval := fs.Duration("interval", 60*time.Second, "Heartbeat interval")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.DeploymentToken == "" {
		return errors.New("no deployment token configured; run 'snapsec-ctl install --deployment-token <token>' first")
	}

	c := client.New(cfg.AdminURL, cfg.DeploymentToken)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	send := func() {
		resp, err := c.SendHeartbeat(buildHeartbeatMeta(cfg))
		if err != nil {
			fmt.Fprintf(os.Stderr, "[snapsec-ctl-daemon] heartbeat error: %v\n", err)
			return
		}
		fmt.Printf("[snapsec-ctl-daemon] heartbeat ok (licenseStatus=%s, revoked=%v)\n", resp.LicenseStatus, resp.Revoked)
	}

	fmt.Printf("[snapsec-ctl-daemon] starting heartbeat loop (interval=%s, admin=%s)\n", *interval, cfg.AdminURL)
	send()

	ticker := time.NewTicker(*interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			send()
		case sig := <-sigCh:
			fmt.Printf("[snapsec-ctl-daemon] received %s, exiting\n", sig)
			return nil
		}
	}
}

func Heartbeat(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.DeploymentToken == "" {
		return errors.New("no deployment token configured; run 'snapsec-ctl install --deployment-token <token>' first")
	}

	c := client.New(cfg.AdminURL, cfg.DeploymentToken)
	resp, err := c.SendHeartbeat(buildHeartbeatMeta(cfg))
	if err != nil {
		return err
	}
	fmt.Printf("Heartbeat recorded (instanceId=%s, licenseStatus=%s, revoked=%v)\n", resp.InstanceID, resp.LicenseStatus, resp.Revoked)
	return nil
}

func Status(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	fmt.Printf("Config path:       %s\n", config.ResolvePath())
	fmt.Printf("Admin URL:         %s\n", cfg.AdminURL)
	fmt.Printf("Channel:           %s\n", cfg.Channel)
	fmt.Printf("Install dir:       %s\n", cfg.InstallDir)
	fmt.Printf("Installed version: %s\n", fallback(cfg.InstalledVersion, "none"))
	fmt.Printf("Token configured:  %v\n", cfg.DeploymentToken != "")

	if runtime.GOOS == "linux" {
		out, err := exec.Command("systemctl", "is-active", "snapsec-ctl.service").Output()
		if err == nil {
			fmt.Printf("Daemon status:     %s\n", strings.TrimSpace(string(out)))
		} else {
			fmt.Println("Daemon status:     inactive")
		}
	}

	composeFile := filepath.Join(cfg.InstallDir, "docker-compose.yaml")
	if _, err := os.Stat(composeFile); err == nil {
		fmt.Println("\nContainers:")
		_ = runCmd(cfg.InstallDir, "docker", "compose", "-f", composeFile, "ps")
	}
	return nil
}

func deployBundle(cfg *config.Config, requestedVersion string, isUpgrade bool) error {
	c := client.New(cfg.AdminURL, cfg.DeploymentToken)
	fmt.Printf("Fetching release metadata from %s (channel=%s)...\n", cfg.AdminURL, cfg.Channel)

	meta, err := c.PullRelease(cfg.Channel, requestedVersion)
	if err != nil {
		return err
	}

	if requestedVersion != "" && meta.Version != "" && !strings.EqualFold(meta.Version, requestedVersion) {
		fmt.Fprintf(os.Stderr, "Warning: requested version %s, server returned %s\n", requestedVersion, meta.Version)
	}

	tmpDir, err := os.MkdirTemp("", "snapsec-ctl-release-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	bundlePath := filepath.Join(tmpDir, fallback(meta.FileName, "release.tar.gz"))
	fmt.Printf("Downloading release %s...\n", meta.Version)
	if err := c.DownloadBundle(meta.DownloadURL, bundlePath); err != nil {
		return err
	}

	if meta.SHA256 != "" {
		actual, err := fileSHA256(bundlePath)
		if err != nil {
			return err
		}
		if !strings.EqualFold(actual, meta.SHA256) {
			return fmt.Errorf("checksum mismatch: expected %s, got %s", meta.SHA256, actual)
		}
		fmt.Println("Checksum verified.")
	}

	if err := os.MkdirAll(cfg.InstallDir, 0o755); err != nil {
		return fmt.Errorf("failed to create install dir %s: %w", cfg.InstallDir, err)
	}

	fmt.Printf("Extracting bundle into %s...\n", cfg.InstallDir)
	if err := runCmd("", "tar", "-xzf", bundlePath, "-C", cfg.InstallDir); err != nil {
		return fmt.Errorf("failed to extract bundle: %w", err)
	}

	imagesTar := filepath.Join(cfg.InstallDir, "images.tar")
	if _, err := os.Stat(imagesTar); err == nil {
		fmt.Println("Loading Docker images...")
		if err := runCmd(cfg.InstallDir, "docker", "load", "-i", imagesTar); err != nil {
			return fmt.Errorf("docker load failed: %w", err)
		}
		_ = os.Remove(imagesTar)
	}

	envPath := filepath.Join(cfg.InstallDir, ".env")
	envExamplePath := filepath.Join(cfg.InstallDir, ".env.example")
	if _, err := os.Stat(envPath); errors.Is(err, os.ErrNotExist) {
		if data, err := os.ReadFile(envExamplePath); err == nil {
			if err := os.WriteFile(envPath, data, 0o600); err != nil {
				return fmt.Errorf("failed to initialize .env: %w", err)
			}
			fmt.Println("Initialized .env from .env.example")
		}
	}

	composeFile := filepath.Join(cfg.InstallDir, "docker-compose.yaml")
	if _, err := os.Stat(composeFile); err == nil {
		upArgs := []string{"compose", "-f", composeFile, "up", "-d"}
		if isUpgrade {
			upArgs = append(upArgs, "--remove-orphans")
		}
		fmt.Println("Starting services with docker compose...")
		if err := runCmd(cfg.InstallDir, "docker", upArgs...); err != nil {
			return fmt.Errorf("docker compose up failed: %w", err)
		}
	}

	cfg.InstalledVersion = meta.Version
	return nil
}

func installDaemonService() error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("systemd daemon is only supported on Linux (current OS: %s)", runtime.GOOS)
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemctl not found")
	}

	exePath, err := os.Executable()
	if err != nil {
		exePath = "/usr/local/bin/snapsec-ctl"
	}

	unit := fmt.Sprintf(`[Unit]
Description=Snapsec On-Premises Control Daemon
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s daemon
Restart=always
RestartSec=10

[Install]
WantedBy=multi-user.target
`, exePath)

	if err := os.WriteFile(systemdUnitPath, []byte(unit), 0o644); err != nil {
		return err
	}
	if err := runCmd("", "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := runCmd("", "systemctl", "enable", "--now", "snapsec-ctl.service"); err != nil {
		return err
	}
	fmt.Println("Registered and started snapsec-ctl.service")
	return nil
}

func uninstallDaemonService() {
	if runtime.GOOS != "linux" {
		return
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return
	}
	_ = exec.Command("systemctl", "disable", "--now", "snapsec-ctl.service").Run()
	_ = os.Remove(systemdUnitPath)
	_ = exec.Command("systemctl", "daemon-reload").Run()
}

func removeSelfBinary() {
	exePath, err := os.Executable()
	if err != nil || exePath == "" {
		exePath = "/usr/local/bin/snapsec-ctl"
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != "" {
		exePath = resolved
	}
	if err := os.Remove(exePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "Warning: failed to remove %s: %v\n", exePath, err)
	}
}

func buildHeartbeatMeta(cfg *config.Config) map[string]any {
	hostname, _ := os.Hostname()
	return map[string]any{
		"hostname":          hostname,
		"os":                detectOSName(),
		"arch":              runtime.GOARCH,
		"kernel":            detectKernelVersion(),
		"cpuCores":          runtime.NumCPU(),
		"memoryGb":          detectMemoryGB(),
		"diskGb":            detectDiskGB(cfg.InstallDir),
		"hostIp":            detectHostIP(),
		"version":           cfg.InstalledVersion,
		"snapsecCtlVersion": config.Version,
	}
}

func detectOSName() string {
	if runtime.GOOS == "linux" {
		if data, err := os.ReadFile("/etc/os-release"); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(line, "PRETTY_NAME=") {
					val := strings.TrimPrefix(line, "PRETTY_NAME=")
					val = strings.Trim(val, `"'`)
					if val != "" {
						return val
					}
				}
			}
		}
	}
	return runtime.GOOS
}

func detectKernelVersion() string {
	if out, err := exec.Command("uname", "-r").Output(); err == nil {
		if v := strings.TrimSpace(string(out)); v != "" {
			return v
		}
	}
	return runtime.GOOS
}

func detectMemoryGB() float64 {
	if runtime.GOOS == "linux" {
		if data, err := os.ReadFile("/proc/meminfo"); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(line, "MemTotal:") {
					fields := strings.Fields(line)
					if len(fields) >= 2 {
						if kb, err := strconv.ParseFloat(fields[1], 64); err == nil {
							return float64(int((kb/1024/1024)*10+0.5)) / 10
						}
					}
				}
			}
		}
	} else if runtime.GOOS == "darwin" {
		if out, err := exec.Command("sysctl", "-n", "hw.memsize").Output(); err == nil {
			if b, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64); err == nil {
				return float64(int((b/1024/1024/1024)*10+0.5)) / 10
			}
		}
	}
	return 0
}

func detectDiskGB(targetPath string) float64 {
	p := targetPath
	if p == "" {
		p = "/"
	}
	if _, err := os.Stat(p); err != nil {
		p = "/"
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return 0
	}
	totalBytes := float64(st.Blocks) * float64(st.Bsize)
	return float64(int((totalBytes/1024/1024/1024)*10+0.5)) / 10
}

func detectHostIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if ipNet, ok := addr.(*net.IPNet); ok {
				ip := ipNet.IP.To4()
				if ip != nil && !ip.IsLoopback() {
					return ip.String()
				}
			}
		}
	}
	return ""
}

func runCmd(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fallback(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
