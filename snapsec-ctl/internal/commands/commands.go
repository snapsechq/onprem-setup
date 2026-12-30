package commands

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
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
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/snapsechq/onprem-setup/snapsec-ctl/internal/client"
	"github.com/snapsechq/onprem-setup/snapsec-ctl/internal/config"
)

const systemdUnitPath = "/etc/systemd/system/snapsec-ctl.service"

const embeddedLicensePublicKey = `-----BEGIN PUBLIC KEY-----
MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAvxWa8NFvRMbsujWpqO1j
eTXmjV01vRuekfCC/bGbTp8giDcrVaXp6+4rEuxYB7ENdrsb6F+WUnH+67zldpyK
qNlNCE4kf67vDKuLUO4AdXq9EiyuOX246+xLJwzMtpBl5CuEvZdlJV2ryPkhOmRS
9jcZHnA4sQ4ps9m1n5XIomlSkT0q51mY5/hX873lIsHskqAIvEm2aLuzRaT2f8Et
LnbyhXT1KKFmUNm0cDVzphoAP0nW7vilTgItKJvPEwEjo7n4ji2bG1znJGCzTUOv
1ofgTqAQNmirTZ07Cm/bR8d0jedLuCDw/CCvkdxeCuYp4vYxZeyxbdZbEoVXTae3
hwIDAQAB
-----END PUBLIC KEY-----
`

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
	baseURL := fs.String("base-url", "", "Public base URL for the deployment (e.g. https://suite.example.com)")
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

	if err := deployBundle(cfg, *version, strings.TrimSpace(*baseURL), false); err != nil {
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

	envPath := filepath.Join(cfg.InstallDir, ".env")
	if err := upsertEnvVar(envPath, "DEPLOYMENT_TOKEN", cfg.DeploymentToken); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: failed to write DEPLOYMENT_TOKEN to %s: %v\n", envPath, err)
	}

	keyPath, err := ensureLicensePublicKey(cfg.InstallDir)
	if err != nil {
		return fmt.Errorf("failed to write license public key: %w", err)
	}
	fmt.Printf("License public key written to %s\n", keyPath)

	fmt.Printf("Instance enrolled (instanceId=%s, licenseStatus=%s)\n", resp.InstanceID, resp.LicenseStatus)
	return nil
}

func GeneratePublicKey(args []string) error {
	fs := flag.NewFlagSet("generate-public-key", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Target directory (writes <dir>/licensing_keys/license_public.pem)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	keyPath, err := ensureLicensePublicKey(strings.TrimSpace(*dir))
	if err != nil {
		return fmt.Errorf("failed to write license public key: %w", err)
	}
	fmt.Printf("License public key written to %s\n", keyPath)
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

	if err := deployBundle(cfg, *version, "", true); err != nil {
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

func Rollback(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	fs := flag.NewFlagSet("rollback", flag.ContinueOnError)
	installDir := fs.String("install-dir", cfg.InstallDir, "Installation directory")
	backupName := fs.String("backup", "", "Specific backup directory name to restore (defaults to latest)")
	listOnly := fs.Bool("list", false, "List available configuration backups")
	if err := fs.Parse(args); err != nil {
		return err
	}

	backupsRoot := filepath.Join(*installDir, ".backups")
	entries, err := os.ReadDir(backupsRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no backups found in %s", backupsRoot)
		}
		return err
	}

	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)

	if len(dirs) == 0 {
		return fmt.Errorf("no backups found in %s", backupsRoot)
	}

	if *listOnly {
		fmt.Println("Available backups:")
		for i := len(dirs) - 1; i >= 0; i-- {
			fmt.Printf("  - %s\n", dirs[i])
		}
		return nil
	}

	targetName := *backupName
	if targetName == "" {
		targetName = dirs[len(dirs)-1]
	}

	backupDir := filepath.Join(backupsRoot, targetName)
	if _, err := os.Stat(backupDir); err != nil {
		return fmt.Errorf("backup %q not found in %s", targetName, backupsRoot)
	}

	fmt.Printf("Rolling back configuration from %s...\n", backupDir)
	restoredVersion, err := restoreBackup(*installDir, backupDir)
	if err != nil {
		return err
	}

	composeFile := filepath.Join(*installDir, "docker-compose.yaml")
	if _, err := os.Stat(composeFile); err == nil {
		if err := runCmd(*installDir, "docker", "compose", "-f", composeFile, "up", "-d", "--remove-orphans"); err != nil {
			return fmt.Errorf("docker compose up failed during rollback: %w", err)
		}
	}

	if restoredVersion != "" {
		cfg.InstalledVersion = restoredVersion
		_ = config.Save(cfg)
	}

	fmt.Printf("Rolled back to %s (%s)\n", targetName, fallback(restoredVersion, "unknown version"))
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
		fmt.Printf("[snapsec-ctl-daemon] heartbeat ok (licenseStatus=%s, revoked=%v, actions=%d)\n", resp.LicenseStatus, resp.Revoked, len(resp.PendingActions))

		for _, act := range resp.PendingActions {
			handleDaemonAction(c, cfg, act)
		}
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

func deployBundle(cfg *config.Config, requestedVersion, baseURL string, isUpgrade bool) error {
	if err := os.MkdirAll(cfg.InstallDir, 0o755); err != nil {
		return fmt.Errorf("failed to create install dir %s: %w", cfg.InstallDir, err)
	}

	composeFile := filepath.Join(cfg.InstallDir, "docker-compose.yaml")
	imagesTar := filepath.Join(cfg.InstallDir, "images.tar")
	_, composeErr := os.Stat(composeFile)
	_, imagesTarErr := os.Stat(imagesTar)
	loadedImages := listSnapsecImageIDs()

	alreadyPrepared := !isUpgrade &&
		composeErr == nil &&
		errors.Is(imagesTarErr, os.ErrNotExist) &&
		len(loadedImages) > 0

	var backupDir string
	var previousImageIDs []string
	resolvedVersion := cfg.InstalledVersion

	if alreadyPrepared {
		if resolvedVersion == "" {
			resolvedVersion = readManifestVersion(filepath.Join(cfg.InstallDir, "manifest.json"))
		}
		fmt.Printf("Bundle and images already present in %s; skipping download (use 'snapsec-ctl upgrade' to pull a new release).\n", cfg.InstallDir)
	} else {
		c := client.New(cfg.AdminURL, cfg.DeploymentToken)
		fmt.Printf("Fetching release metadata from %s (channel=%s)...\n", cfg.AdminURL, cfg.Channel)

		meta, err := c.PullRelease(cfg.Channel, requestedVersion)
		if err != nil {
			return err
		}

		if requestedVersion != "" && meta.Version != "" && !strings.EqualFold(meta.Version, requestedVersion) {
			fmt.Fprintf(os.Stderr, "Warning: requested version %s, server returned %s\n", requestedVersion, meta.Version)
		}

		tmpDir, err := os.MkdirTemp(cfg.InstallDir, ".snapsec-ctl-release-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmpDir)

		bundlePath := filepath.Join(tmpDir, fallback(meta.FileName, "release.tar.gz"))
		fmt.Printf("Downloading release %s...\n", meta.Version)
		if err := c.DownloadBundle(meta.DownloadURL, bundlePath, meta.FileSizeBytes); err != nil {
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

		if isUpgrade {
			backupDir, err = snapshotInstallState(cfg)
			if err != nil {
				return fmt.Errorf("failed to backup current configuration before upgrade: %w", err)
			}
			fmt.Printf("Saved previous configuration backup to %s\n", backupDir)
			previousImageIDs = loadedImages
		}

		fmt.Printf("Extracting bundle into %s...\n", cfg.InstallDir)
		if err := runCmd("", "tar", "-xzf", bundlePath, "-C", cfg.InstallDir); err != nil {
			return fmt.Errorf("failed to extract bundle: %w", err)
		}

		if _, err := os.Stat(imagesTar); err == nil {
			fmt.Println("Loading Docker images...")
			if err := runCmd(cfg.InstallDir, "docker", "load", "-i", imagesTar); err != nil {
				return fmt.Errorf("docker load failed: %w", err)
			}
			_ = os.Remove(imagesTar)
		}

		resolvedVersion = meta.Version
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
	if _, err := os.Stat(envPath); err == nil {
		if err := ensureEnvSecrets(envPath, baseURL); err != nil {
			return fmt.Errorf("failed to configure secrets in .env: %w", err)
		}
		if cfg.DeploymentToken != "" {
			if err := upsertEnvVar(envPath, "DEPLOYMENT_TOKEN", cfg.DeploymentToken); err != nil {
				return fmt.Errorf("failed to set DEPLOYMENT_TOKEN in .env: %w", err)
			}
		}
	}

	if err := ensureAuthKeys(cfg.InstallDir); err != nil {
		return fmt.Errorf("failed to generate RSA keys: %w", err)
	}
	if _, err := ensureLicensePublicKey(cfg.InstallDir); err != nil {
		return fmt.Errorf("failed to write license public key: %w", err)
	}
	if err := ensureMongoKeyfile(cfg.InstallDir); err != nil {
		return fmt.Errorf("failed to generate MongoDB keyfile: %w", err)
	}

	if _, err := os.Stat(composeFile); err == nil {
		if err := clampComposeCPUs(composeFile); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to adjust compose CPU limits: %v\n", err)
		}
		upArgs := []string{"compose", "-f", composeFile, "up", "-d"}
		if isUpgrade {
			upArgs = append(upArgs, "--remove-orphans")
		}
		fmt.Println("Starting services with docker compose...")
		if err := runCmd(cfg.InstallDir, "docker", upArgs...); err != nil {
			if isUpgrade && backupDir != "" {
				fmt.Fprintf(os.Stderr, "Upgrade failed (%v); restoring previous configuration from %s...\n", err, backupDir)
				_, _ = restoreBackup(cfg.InstallDir, backupDir)
				_ = runCmd(cfg.InstallDir, "docker", "compose", "-f", composeFile, "up", "-d", "--remove-orphans")
			}
			return fmt.Errorf("docker compose up failed: %w", err)
		}

		if isUpgrade {
			if err := verifyComposeBoot(cfg.InstallDir, composeFile); err != nil {
				if backupDir != "" {
					fmt.Fprintf(os.Stderr, "New containers failed health check (%v); rolling back to %s...\n", err, backupDir)
					_, _ = restoreBackup(cfg.InstallDir, backupDir)
					_ = runCmd(cfg.InstallDir, "docker", "compose", "-f", composeFile, "up", "-d", "--remove-orphans")
				}
				return err
			}
			cleanupSupersededImages(previousImageIDs)
		}
	}

	cfg.InstalledVersion = resolvedVersion
	return nil
}

func readManifestVersion(manifestPath string) string {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return ""
	}
	return m.Version
}

func handleDaemonAction(c *client.Client, cfg *config.Config, act client.InstanceAction) {
	fmt.Printf("[snapsec-ctl-daemon] executing action id=%s type=%s\n", act.ID, act.Type)
	switch act.Type {
	case "upgrade":
		prevVersion := cfg.InstalledVersion
		requestedVersion, _ := act.Payload["version"].(string)
		if ch, ok := act.Payload["channel"].(string); ok && ch != "" {
			cfg.Channel = ch
		}

		if err := deployBundle(cfg, requestedVersion, "", true); err != nil {
			fmt.Fprintf(os.Stderr, "[snapsec-ctl-daemon] upgrade action %s failed: %v\n", act.ID, err)
			_ = c.ReportActionResult(act.ID, "failed", map[string]any{
				"previousVersion": prevVersion,
			}, err.Error())
			return
		}

		_ = config.Save(cfg)
		fmt.Printf("[snapsec-ctl-daemon] upgrade action %s completed (%s -> %s)\n", act.ID, prevVersion, cfg.InstalledVersion)
		_ = c.ReportActionResult(act.ID, "completed", map[string]any{
			"previousVersion": prevVersion,
			"newVersion":      cfg.InstalledVersion,
		}, "")
	default:
		_ = c.ReportActionResult(act.ID, "failed", nil, fmt.Sprintf("unsupported action type: %s", act.Type))
	}
}

type backupMeta struct {
	Version   string `json:"version"`
	CreatedAt string `json:"createdAt"`
}

func snapshotInstallState(cfg *config.Config) (string, error) {
	ts := time.Now().UTC().Format("20060102-150405")
	ver := fallback(cfg.InstalledVersion, "unknown")
	backupDir := filepath.Join(cfg.InstallDir, ".backups", fmt.Sprintf("%s-%s", ts, ver))
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return "", err
	}

	items := []string{"docker-compose.yaml", ".env", ".env.example", "configs", "scripts"}
	for _, item := range items {
		src := filepath.Join(cfg.InstallDir, item)
		if _, err := os.Stat(src); err == nil {
			_ = copyRecursive(src, filepath.Join(backupDir, item))
		}
	}

	metaBytes, _ := json.MarshalIndent(backupMeta{
		Version:   cfg.InstalledVersion,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	_ = os.WriteFile(filepath.Join(backupDir, "backup-meta.json"), metaBytes, 0o644)
	return backupDir, nil
}

func restoreBackup(installDir, backupDir string) (string, error) {
	items := []string{"docker-compose.yaml", ".env", ".env.example", "configs", "scripts"}
	for _, item := range items {
		src := filepath.Join(backupDir, item)
		if _, err := os.Stat(src); err == nil {
			dst := filepath.Join(installDir, item)
			_ = os.RemoveAll(dst)
			if err := copyRecursive(src, dst); err != nil {
				return "", fmt.Errorf("failed to restore %s: %w", item, err)
			}
		}
	}

	var meta backupMeta
	if data, err := os.ReadFile(filepath.Join(backupDir, "backup-meta.json")); err == nil {
		_ = json.Unmarshal(data, &meta)
	}
	return meta.Version, nil
}

func copyRecursive(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, info.Mode())
	}
	if err := os.MkdirAll(dst, info.Mode()); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := copyRecursive(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func listSnapsecImageIDs() []string {
	out, err := exec.Command("docker", "images", "--format", "{{.ID}}", "snapsec/*").Output()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var ids []string
	for _, line := range strings.Split(string(out), "\n") {
		id := strings.TrimSpace(line)
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func verifyComposeBoot(installDir, composeFile string) error {
	time.Sleep(3 * time.Second)
	cmd := exec.Command("docker", "compose", "-f", composeFile, "ps", "--status", "exited", "--format", "{{.Name}}")
	cmd.Dir = installDir
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	exited := strings.TrimSpace(string(out))
	if exited != "" {
		return fmt.Errorf("containers exited after startup: %s", strings.ReplaceAll(exited, "\n", ", "))
	}
	return nil
}

func cleanupSupersededImages(previousIDs []string) {
	if len(previousIDs) == 0 {
		return
	}
	currentIDs := map[string]bool{}
	for _, id := range listSnapsecImageIDs() {
		currentIDs[id] = true
	}
	for _, oldID := range previousIDs {
		if !currentIDs[oldID] {
			_ = exec.Command("docker", "rmi", oldID).Run()
		}
	}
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

func readEnvValue(envPath, key string) string {
	data, err := os.ReadFile(envPath)
	if err != nil {
		return ""
	}
	prefix := key + "="
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, prefix)), `"'`)
		}
	}
	return ""
}

func randomHex(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func ensureEnvSecrets(envPath, baseURL string) error {
	if readEnvValue(envPath, "ENCRYPTION_KEY") == "" {
		k, err := randomHex(32)
		if err != nil {
			return err
		}
		if err := upsertEnvVar(envPath, "ENCRYPTION_KEY", k); err != nil {
			return err
		}
		fmt.Println("Generated ENCRYPTION_KEY in .env")
	}

	if readEnvValue(envPath, "SERVICE_KEY") == "" {
		k, err := randomHex(32)
		if err != nil {
			return err
		}
		if err := upsertEnvVar(envPath, "SERVICE_KEY", k); err != nil {
			return err
		}
		fmt.Println("Generated SERVICE_KEY in .env")
	}

	if baseURL != "" {
		if err := upsertEnvVar(envPath, "BASE_URL", baseURL); err != nil {
			return err
		}
	}
	return nil
}

func ensureAuthKeys(installDir string) error {
	keysDir := filepath.Join(installDir, "keys")
	privPath := filepath.Join(keysDir, "private.pem")
	pubPath := filepath.Join(keysDir, "public.pem")

	_, privErr := os.Stat(privPath)
	_, pubErr := os.Stat(pubPath)
	if privErr == nil && pubErr == nil {
		return nil
	}

	if err := os.MkdirAll(keysDir, 0o755); err != nil {
		return err
	}

	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}

	privPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privKey),
	})
	if err := os.WriteFile(privPath, privPEM, 0o600); err != nil {
		return err
	}

	pubDER, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		return err
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: pubDER,
	})
	if err := os.WriteFile(pubPath, pubPEM, 0o644); err != nil {
		return err
	}

	fmt.Println("Generated RSA keys in keys/private.pem and keys/public.pem")
	return nil
}

func ensureMongoKeyfile(installDir string) error {
	keyfilePath := filepath.Join(installDir, "configs", "mongo-keyfile")
	if _, err := os.Stat(keyfilePath); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(keyfilePath), 0o755); err != nil {
		return err
	}
	buf := make([]byte, 756)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	encoded := base64.StdEncoding.EncodeToString(buf) + "\n"
	if err := os.WriteFile(keyfilePath, []byte(encoded), 0o400); err != nil {
		return err
	}
	fmt.Println("Generated MongoDB keyfile at configs/mongo-keyfile")
	return nil
}

func clampComposeCPUs(composeFile string) error {
	data, err := os.ReadFile(composeFile)
	if err != nil {
		return err
	}
	maxCPUs := float64(runtime.NumCPU())
	if maxCPUs < 1 {
		maxCPUs = 1
	}

	lines := strings.Split(string(data), "\n")
	changed := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "cpus:") {
			continue
		}
		valStr := strings.TrimSpace(strings.TrimPrefix(trimmed, "cpus:"))
		valStr = strings.Trim(valStr, `"'`)
		val, err := strconv.ParseFloat(valStr, 64)
		if err != nil || val <= maxCPUs {
			continue
		}
		indentLen := len(line) - len(strings.TrimLeft(line, " \t"))
		indent := line[:indentLen]
		lines[i] = fmt.Sprintf("%scpus: %g", indent, maxCPUs)
		changed = true
	}

	if !changed {
		return nil
	}
	fmt.Printf("Adjusted docker-compose.yaml CPU limits to host maximum (%g CPUs)\n", maxCPUs)
	return os.WriteFile(composeFile, []byte(strings.Join(lines, "\n")), 0o644)
}

func ensureLicensePublicKey(baseDir string) (string, error) {
	if baseDir == "" {
		baseDir = "."
	}
	keysDir := filepath.Join(baseDir, "licensing_keys")
	if err := os.MkdirAll(keysDir, 0o755); err != nil {
		return "", err
	}
	keyPath := filepath.Join(keysDir, "license_public.pem")
	if err := os.WriteFile(keyPath, []byte(embeddedLicensePublicKey), 0o644); err != nil {
		return "", err
	}
	return keyPath, nil
}

func upsertEnvVar(envPath, key, value string) error {
	data, err := os.ReadFile(envPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return os.WriteFile(envPath, []byte(key+"="+value+"\n"), 0o600)
		}
		return err
	}
	lines := strings.Split(string(data), "\n")
	prefix := key + "="
	entry := prefix + value
	replaced := false
	for i, line := range lines {
		if strings.HasPrefix(line, prefix) {
			lines[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines[len(lines)-1] = entry
			lines = append(lines, "")
		} else {
			lines = append(lines, entry)
		}
	}
	return os.WriteFile(envPath, []byte(strings.Join(lines, "\n")), 0o600)
}

func fallback(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
