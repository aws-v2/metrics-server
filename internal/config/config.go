package config

import (
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	DB               DBConfig
	NATS             NATSConfig
	AppProfile       string
	HTTPAddr         string
	UsageIngestToken string
	BillingHTTPToken string
}

type DBConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Database string
	SSLMode  string
}

type NATSConfig struct {
	URL      string
	User     string
	Password string
	Prefix   string
}

func (n NATSConfig) HostPort() (string, int) {
	rem := n.URL
	if i := strings.Index(rem, "://"); i != -1 {
		rem = rem[i+3:]
	}
	if i := strings.Index(rem, "@"); i != -1 {
		rem = rem[i+1:]
	}
	parts := strings.Split(rem, ":")
	host := parts[0]
	port := 4222
	if len(parts) > 1 {
		if p, err := strconv.Atoi(parts[1]); err == nil {
			port = p
		}
	}
	return host, port
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	appProfile := getEnv("APP_PROFILE", "dev")
	log.Printf("Loading configuration for profile: %s", appProfile)

	natsUser := getEnv("NATS_USER", "")
	natsPassword := getEnv("NATS_PASSWORD", "")
	if (appProfile == "dev" || appProfile == "staging") && natsUser == "" {
		natsUser = "auth-server"
		natsPassword = "auth-secret"
	}

	return &Config{
		AppProfile:       appProfile,
		HTTPAddr:         getEnv("HTTP_ADDR", ":8040"),
		UsageIngestToken: getEnv("USAGE_INGEST_TOKEN", ""),
		BillingHTTPToken: getEnv("BILLING_HTTP_TOKEN", getEnv("USAGE_INGEST_TOKEN", "")),
		DB: DBConfig{
			Host:     getEnv("DB_HOST", "localhost"),
			Port:     getEnvInt("DB_PORT", 5432),
			User:     getEnv("DB_USER", "root"),
			Password: getEnv("DB_PASSWORD", "root"),
			Database: getEnv("DB_NAME", "metrics_db"),
			SSLMode:  getEnv("DB_SSLMODE", "disable"),
		},
		NATS: NATSConfig{
			URL:      getEnv("NATS_URL", "nats://localhost:6422"),
			User:     natsUser,
			Password: natsPassword,
			Prefix:   getEnv("NATS_PREFIX", "dev.v1"),
		},
	}, nil
}

func (db DBConfig) ConnectionString() string {
	return "host=" + db.Host +
		" port=" + strconv.Itoa(db.Port) +
		" user=" + db.User +
		" password=" + db.Password +
		" dbname=" + db.Database +
		" sslmode=" + db.SSLMode
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultVal int) int {
	if val := os.Getenv(key); val != "" {
		if intVal, err := strconv.Atoi(val); err == nil {
			return intVal
		}
	}
	return defaultVal
}

func CheckReachability(host string, port int, serviceName, profile string) error {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	const (
		maxAttempts = 5
		delay       = 2 * time.Second
	)

	var err error
	for i := 1; i <= maxAttempts; i++ {
		log.Printf("[%s][%s] Checking reachability of %s (attempt %d/%d)...", profile, serviceName, addr, i, maxAttempts)
		conn, dialErr := net.DialTimeout("tcp", addr, 2*time.Second)
		if dialErr == nil {
			_ = conn.Close()
			log.Printf("[%s][%s] Reachability check successful for %s", profile, serviceName, addr)
			return nil
		}
		err = dialErr
		if i < maxAttempts {
			time.Sleep(delay)
		}
	}

	return fmt.Errorf("[%s] %s at %s is not reachable after %d attempts: %w", profile, serviceName, addr, maxAttempts, err)
}
