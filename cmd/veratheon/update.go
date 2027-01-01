package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/updater"
)

func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	checkOnly := fs.Bool("check", false, "Only check whether a newer release is available")
	force := fs.Bool("force", false, "Reinstall even if already on the latest version")
	version := fs.String("version", "", "Install a specific release tag (e.g. v0.1.5)")
	verifyAtt := fs.Bool("verify-attestation", false, "Verify GitHub SLSA build provenance with gh CLI")
	noRestart := fs.Bool("no-restart", false, "Do not restart a running Veratheon server after updating")
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	if *checkOnly {
		chk, err := updater.Check(ctx, updater.CheckOptions{CurrentVersion: buildVersion})
		if err != nil {
			return err
		}
		if chk.UpdateAvailable {
			fmt.Printf("Update available: %s -> %s (%s)\nRun: veratheon update\n", fullBuildID(), chk.Latest, chk.ReleaseURL)
		} else {
			fmt.Printf("Up to date (%s; latest release %s).\n", fullBuildID(), chk.Latest)
		}
		return nil
	}

	if *version != "" {
		fmt.Printf("Updating Veratheon (%s -> %s)...\n", fullBuildID(), *version)
	} else {
		fmt.Printf("Checking for updates (current: %s)...\n", fullBuildID())
	}

	res, err := updater.Install(ctx, updater.InstallOptions{
		CurrentVersion:    buildVersion,
		TargetVersion:     *version,
		Force:             *force,
		VerifyAttestation: *verifyAtt,
	})
	if err != nil {
		return err
	}
	if !res.Installed {
		if *version != "" && updater.CompareVersions(buildVersion, res.ToVersion) > 0 {
			fmt.Printf("Current version (%s) is newer than %s; pass --force to downgrade.\n", fullBuildID(), res.ToVersion)
			return nil
		}
		fmt.Printf("Already up to date (%s).\n", fullBuildID())
		return nil
	}

	shortSum := res.Checksum
	if len(shortSum) > 12 {
		shortSum = shortSum[:12]
	}
	fmt.Printf("Verified SHA-256 (%s...) and installed %s to %s\n", shortSum, res.ToVersion, res.TargetBin)
	if res.VerifiedVersion != "" {
		fmt.Printf("Ready: %s\n", res.VerifiedVersion)
	}

	if *noRestart {
		return nil
	}
	defListen, _ := defaultPorts()
	port := readAgentPort(*configDir)
	if port <= 0 {
		port = defListen
	}
	if !probeRunning(port) && !isVeratheonPID(readPID(*configDir)) {
		return nil
	}
	fmt.Println("Restarting running Veratheon server...")
	restartArgs := []string{"restart", "--config-dir", *configDir}
	if port != defListen {
		restartArgs = append(restartArgs, "--port", strconv.Itoa(port))
	}
	cmd := exec.Command(res.TargetBin, restartArgs...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
