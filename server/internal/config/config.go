package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/viper"
)

type Config struct {
	HTTP   HTTPConfig   `mapstructure:"http"`
	MySQL  MySQLConfig  `mapstructure:"mysql"`
	Redis  RedisConfig  `mapstructure:"redis"`
	Log    LogConfig    `mapstructure:"log"`
	JWT    JWTConfig    `mapstructure:"jwt"`
	Upload UploadConfig `mapstructure:"upload"`
	Pprof  PprofConfig  `mapstructure:"pprof"`
}

type HTTPConfig struct {
	Addr string `mapstructure:"addr"`
}

// PprofConfig 性能剖析端点配置。
// 默认关闭且只监听回环地址：pprof 会泄露内存与栈信息，不应默认对外可达。
type PprofConfig struct {
	Enabled   bool   `mapstructure:"enabled"`
	Addr      string `mapstructure:"addr"`
	MutexRate int    `mapstructure:"mutexRate"`
	BlockRate int    `mapstructure:"blockRate"`
}

type UploadConfig struct {
	Dir       string `mapstructure:"dir"`
	URLPrefix string `mapstructure:"urlPrefix"`
}

type MySQLConfig struct {
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	User     string `mapstructure:"user"`
	Password string `mapstructure:"password"`
	Database string `mapstructure:"database"`
}

func (m MySQLConfig) DSN() string {
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True&loc=Local&timeout=5s&readTimeout=10s&writeTimeout=10s",
		m.User, m.Password, m.Host, m.Port, m.Database)
}

type RedisConfig struct {
	Addr     string `mapstructure:"addr"`
	Password string `mapstructure:"password"`
	DB       int    `mapstructure:"db"`
}

type LogConfig struct {
	Level string `mapstructure:"level"`
}

type JWTConfig struct {
	Secret              string `mapstructure:"secret"`
	AccessExpireMinutes int    `mapstructure:"accessExpireMinutes"`
	RefreshExpireDays   int    `mapstructure:"refreshExpireDays"`
}

// MustLoad 读取 configs/config.yaml；找不到文件时使用默认值，便于先跑起来
func MustLoad() *Config {
	v := viper.New()
	v.SetConfigName("config")
	v.SetConfigType("yaml")
	v.AddConfigPath("./configs")
	v.AddConfigPath("../configs")
	v.SetEnvPrefix("MW")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	setDefaults(v)

	if err := v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if !errors.As(err, &notFound) {
			panic(fmt.Sprintf("read config: %v", err))
		}
	}

	// 本机覆盖配置（可选，不入库）：configs/config.local.yaml
	v.SetConfigName("config.local")
	if err := v.MergeInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if !errors.As(err, &notFound) {
			panic(fmt.Sprintf("merge local config: %v", err))
		}
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		panic(fmt.Sprintf("unmarshal config: %v", err))
	}
	return &cfg
}

func setDefaults(v *viper.Viper) {
	v.SetDefault("http.addr", ":8080")
	v.SetDefault("mysql.host", "127.0.0.1")
	v.SetDefault("mysql.port", 3306)
	v.SetDefault("mysql.user", "root")
	v.SetDefault("mysql.password", "miniwechat")
	v.SetDefault("mysql.database", "miniwechat")
	v.SetDefault("redis.addr", "127.0.0.1:6379")
	v.SetDefault("redis.password", "")
	v.SetDefault("redis.db", 0)
	v.SetDefault("log.level", "info")
	v.SetDefault("jwt.secret", "dev-only-secret-change-me")
	v.SetDefault("jwt.accessExpireMinutes", 120)
	v.SetDefault("jwt.refreshExpireDays", 7)
	v.SetDefault("upload.dir", "./uploads")
	v.SetDefault("upload.urlPrefix", "/uploads")
	// pprof 默认关闭；压测时用 MW_PPROF_ENABLED=true 或 config.local.yaml 打开
	v.SetDefault("pprof.enabled", false)
	v.SetDefault("pprof.addr", "127.0.0.1:6060")
	v.SetDefault("pprof.mutexRate", 0)
	v.SetDefault("pprof.blockRate", 0)
}
