package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	Port          string
	DBPath        string
	SessionSecret string
}

// Загружаем настройки перед открытием базы
func LoadConfig() (Config, error) {
	var cfg Config

	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		return cfg, err
	}

	cfg.Port = os.Getenv("PORT")
	cfg.DBPath = os.Getenv("DB_PATH")
	cfg.SessionSecret = os.Getenv("SESSION_SECRET")

	port, err := strconv.Atoi(cfg.Port)
	if err != nil || port < 1 || port > 65535 {
		return cfg, fmt.Errorf("проверь PORT в .env")
	}
	if cfg.DBPath == "" {
		return cfg, fmt.Errorf("укажи DB_PATH в .env")
	}
	if len(cfg.SessionSecret) < 32 {
		return cfg, fmt.Errorf("SESSION_SECRET должен быть не короче 32 символов")
	}
	return cfg, nil
}
