package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"ai-guard-proxy/internal/app"
	"ai-guard-proxy/internal/config"
)

func main() {
	configPath := flag.String("config", envOrDefault("AI_GUARD_CONFIG", "config.toml"), "Path to TOML config file")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("ai-guard-proxy", app.Version)
		return
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("[FATAL] load config failed (ensure %s exists): %v", *configPath, err)
	}

	if err := app.Run(cfg); err != nil {
		log.Fatalf("[FATAL] server exited with error: %v", err)
	}
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
