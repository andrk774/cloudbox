// Package config читает настройки из переменных окружения.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/andrk774/cloudbox/internal/netx"
)

type Config struct {
	SocialNetURL          string
	SocialNetClientID     string
	SocialNetClientSecret string
	MessengerURL          string
	RedisURL              string
	RedisPrefix           string
	AuthMode              string // standalone | hybrid | ecosystem
	SMTPHost              string
	SMTPPort              string
	SMTPUser              string
	SMTPPassword          string
	SMTPFrom              string
	Listen                string
	DatabaseURL           string
	PublicURL             string // внешний адрес, например https://cloud.example.ru
	Secret                string // ключ для подписи cookie публичных ссылок
	SecretGenerated       bool   // CB_SECRET не задан и сгенерирован при запуске (меняется при каждом перезапуске)
	MailAllowPrivate      bool   // почта: разрешить серверы в локальной сети (и без шифрования — только им)
	MailExtraPorts        string // почта: дополнительные разрешённые порты через запятую (Proton Mail Bridge: 1143,1025)
	AllowRegistration     bool
	DefaultQuotaMB        int64 // 0 — без ограничения
	MaxVersions           int   // сколько старых версий хранить на файл
	TrashDays             int   // через сколько дней чистить корзину
	MaxUploadMB           int64
	TmpDir                string

	Storage     string // local | s3
	DataDir     string
	S3Endpoint  string
	S3Region    string
	S3Bucket    string
	S3Access    string
	S3Secret    string
	S3PathStyle bool

	EncryptionKey string // 64 hex — шифрование блобов AES-256-GCM
	Timezone      string // для дат EXIF без смещения и календаря
	LogFormat     string // text | json
	MetricsToken  string

	BackupDir  string
	BackupHour int
	BackupKeep int

	OIDCIssuer        string
	MangoIssuer       string
	MangoClientID     string
	MangoClientSecret string
	OIDCClientID      string
	OIDCClientSecret  string
	OIDCName          string // подпись кнопки входа
	OIDCAutoCreate    bool
	OIDCLinkByName    bool
	PasswordLogin     bool // false — вход только через OIDC

	// TrustedProxies — CIDR через запятую, от которых принимаются X-Real-IP/X-Forwarded-For; "none" — никому.
	TrustedProxies string

	// Видеозвонки: STUN/TURN-серверы (через запятую) и общий секрет coturn (use-auth-secret).
	STUNURLs   string
	TURNURLs   string
	TURNSecret string

	// Медиасервер звонков (SFU): весь медиатрафик через один UDP-порт; без него — «каждый с каждым».
	SFU          bool
	SFUUDPPort   int
	SFUPublicIPs string // внешний IP сервера за NAT (через запятую)

	WOPIEditorURL    string
	WOPIDiscoveryURL string
	WOPIHostURL      string
}

func Load() Config {
	c := Config{
		AuthMode:              strings.ToLower(env("CB_AUTH_MODE", "standalone")),
		SocialNetURL:          env("CB_SOCIALNET_URL", ""),
		SocialNetClientID:     env("CB_SOCIALNET_CLIENT_ID", ""),
		SocialNetClientSecret: env("CB_SOCIALNET_CLIENT_SECRET", ""),
		MessengerURL:          env("CB_MESSENGER_URL", ""),
		RedisURL:              env("CB_REDIS_URL", ""), RedisPrefix: env("CB_REDIS_PREFIX", "cloudbox:ratelimit:"),
		SMTPHost:          env("CB_SMTP_HOST", ""),
		SMTPPort:          env("CB_SMTP_PORT", "587"),
		SMTPUser:          env("CB_SMTP_USER", ""),
		SMTPPassword:      env("CB_SMTP_PASSWORD", ""),
		SMTPFrom:          env("CB_SMTP_FROM", ""),
		Listen:            env("CB_LISTEN", ":8080"),
		DatabaseURL:       env("CB_DATABASE_URL", "postgres://cloudbox:cloudbox@localhost:5432/cloudbox?sslmode=disable"),
		PublicURL:         strings.TrimRight(env("CB_PUBLIC_URL", "http://localhost:8080"), "/"),
		Secret:            env("CB_SECRET", ""),
		AllowRegistration: envBool("CB_ALLOW_REGISTRATION", false),
		DefaultQuotaMB:    envInt("CB_DEFAULT_QUOTA_MB", 10240),
		MaxVersions:       int(envInt("CB_MAX_VERSIONS", 10)),
		TrashDays:         int(envInt("CB_TRASH_DAYS", 30)),
		MaxUploadMB:       envInt("CB_MAX_UPLOAD_MB", 4096),
		TmpDir:            env("CB_TMP_DIR", os.TempDir()),
		Storage:           env("CB_STORAGE", "local"),
		DataDir:           env("CB_DATA_DIR", "./data"),
		S3Endpoint:        env("CB_S3_ENDPOINT", ""),
		S3Region:          env("CB_S3_REGION", "garage"),
		S3Bucket:          env("CB_S3_BUCKET", "cloudbox"),
		S3Access:          env("CB_S3_ACCESS_KEY", ""),
		S3Secret:          env("CB_S3_SECRET_KEY", ""),
		S3PathStyle:       envBool("CB_S3_PATH_STYLE", true),

		EncryptionKey: env("CB_ENCRYPTION_KEY", ""),
		Timezone:      env("CB_TZ", env("TZ", "Asia/Yekaterinburg")),
		LogFormat:     env("CB_LOG_FORMAT", "text"),
		MetricsToken:  env("CB_METRICS_TOKEN", ""),

		BackupDir:  env("CB_BACKUP_DIR", ""),
		BackupHour: int(envInt("CB_BACKUP_HOUR", 3)),
		BackupKeep: int(envInt("CB_BACKUP_KEEP", 7)),

		OIDCIssuer:        env("CB_OIDC_ISSUER", ""),
		MangoIssuer:       env("CB_MANGO_ISSUER", ""),
		MangoClientID:     env("CB_MANGO_CLIENT_ID", ""),
		MangoClientSecret: env("CB_MANGO_CLIENT_SECRET", ""),
		OIDCClientID:      env("CB_OIDC_CLIENT_ID", ""),
		OIDCClientSecret:  env("CB_OIDC_CLIENT_SECRET", ""),
		OIDCName:          env("CB_OIDC_NAME", "Войти через SSO"),
		OIDCAutoCreate:    envBool("CB_OIDC_AUTO_CREATE", true),
		OIDCLinkByName:    envBool("CB_OIDC_LINK_BY_USERNAME", false),
		PasswordLogin:     envBool("CB_PASSWORD_LOGIN", true),
		TrustedProxies:    env("CB_TRUSTED_PROXIES", netx.DefaultTrustedProxies),

		STUNURLs:   env("CB_STUN_URLS", ""),
		TURNURLs:   env("CB_TURN_URLS", ""),
		TURNSecret: env("CB_TURN_SECRET", ""),

		SFU:          envBool("CB_SFU", false),
		SFUUDPPort:   int(envInt("CB_SFU_UDP_PORT", 7882)),
		SFUPublicIPs: env("CB_SFU_PUBLIC_IP", ""),

		MailAllowPrivate: envBool("CB_MAIL_ALLOW_PRIVATE", false),
		MailExtraPorts:   env("CB_MAIL_EXTRA_PORTS", ""),

		WOPIEditorURL:    strings.TrimRight(env("CB_WOPI_URL", ""), "/"),
		WOPIDiscoveryURL: env("CB_WOPI_DISCOVERY_URL", ""),
		WOPIHostURL:      env("CB_WOPI_HOST_URL", ""),
	}
	if c.WOPIHostURL == "" {
		c.WOPIHostURL = c.PublicURL
	}
	if c.Secret == "" {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		c.Secret = hex.EncodeToString(b)
		c.SecretGenerated = true
		log.Println("WARN: CB_SECRET не задан — сгенерирован временный, пароли публичных ссылок придётся вводить заново после перезапуска")
	}
	return c
}

func env(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v
	}
	return def
}

func envInt(k string, def int64) int64 {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func envBool(k string, def bool) bool {
	if v := os.Getenv(k); v != "" {
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
	}
	return def
}
