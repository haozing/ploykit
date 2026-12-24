package redisx

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

func New(ctx context.Context, url string) (redis.UniversalClient, bool) {
	if url == "" {
		return nil, false
	}
	opt, err := ParseUniversalOptions(url)
	if err != nil {
		return nil, false
	}
	cli := redis.NewUniversalClient(opt)
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := cli.Ping(pingCtx).Err(); err != nil {
		_ = cli.Close()
		return nil, false
	}
	return cli, true
}

func ParseUniversalOptions(raw string) (*redis.UniversalOptions, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("redisx: empty REDIS_URL")
	}
	single, hostList, multi := firstHostURL(raw)
	u, err := url.Parse(single)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "redis", "rediss":
		o, err := redis.ParseURL(raw)
		if err != nil {
			return nil, err
		}
		return universalFromOptions(o), nil
	case "unix":
		o, err := redis.ParseURL(raw)
		if err != nil {
			return nil, err
		}
		sock := o.Addr
		out := universalFromOptions(o)
		out.Addrs = []string{sock}
		out.Dialer = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}
		return out, nil
	case "redis+cluster", "rediss+cluster", "redis+sentinel", "rediss+sentinel":
		scheme := u.Scheme
		isSentinel := strings.HasSuffix(scheme, "+sentinel")
		isCluster := strings.HasSuffix(scheme, "+cluster")
		host := u.Host
		if multi {
			host = hostList
		}
		addrs, err := splitHosts(host)
		if err != nil {
			return nil, err
		}
		out := &redis.UniversalOptions{Addrs: addrs}
		if isCluster {
			// A single configuration endpoint is still a cluster: without this
			// flag NewUniversalClient builds a standalone client that cannot
			// follow MOVED redirects.
			out.IsClusterMode = true
		}
		if strings.HasPrefix(scheme, "rediss") {
			out.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		if err := applyUniversalQuery(u, out, isSentinel); err != nil {
			return nil, err
		}
		if u.User != nil {
			username := u.User.Username()
			password, _ := u.User.Password()
			if isSentinel && out.MasterName == "" {
				// Legacy form: redis+sentinel://<master>:<redis-password>@host
				if username == "" {
					return nil, errors.New("redisx: sentinel URL requires a master name")
				}
				out.MasterName = username
				out.Password = password
			} else {
				out.Username = username
				out.Password = password
			}
		}
		if isSentinel && out.MasterName == "" {
			return nil, errors.New("redisx: sentinel URL requires master name in userinfo (redis+sentinel://master@host:26379) or ?master_name=")
		}
		return out, nil
	default:
		return nil, errors.New("redisx: invalid REDIS_URL scheme " + u.Scheme + " (want redis:// rediss:// unix:// redis+cluster:// rediss+cluster:// redis+sentinel:// rediss+sentinel://)")
	}
}

// universalFromOptions carries every connection/pool setting redis.ParseURL
// derived (including query parameters and TLS) into UniversalOptions, instead
// of dropping all but Addr/DB/username/password.
func universalFromOptions(o *redis.Options) *redis.UniversalOptions {
	return &redis.UniversalOptions{
		Addrs:                        []string{o.Addr},
		ClientName:                   o.ClientName,
		DB:                           o.DB,
		Dialer:                       o.Dialer,
		OnConnect:                    o.OnConnect,
		Protocol:                     o.Protocol,
		Username:                     o.Username,
		Password:                     o.Password,
		CredentialsProvider:          o.CredentialsProvider,
		CredentialsProviderContext:   o.CredentialsProviderContext,
		StreamingCredentialsProvider: o.StreamingCredentialsProvider,
		MaxRetries:                   o.MaxRetries,
		MinRetryBackoff:              o.MinRetryBackoff,
		MaxRetryBackoff:              o.MaxRetryBackoff,
		DialTimeout:                  o.DialTimeout,
		DialerRetries:                o.DialerRetries,
		DialerRetryTimeout:           o.DialerRetryTimeout,
		ReadTimeout:                  o.ReadTimeout,
		WriteTimeout:                 o.WriteTimeout,
		ContextTimeoutEnabled:        o.ContextTimeoutEnabled,
		ReadBufferSize:               o.ReadBufferSize,
		WriteBufferSize:              o.WriteBufferSize,
		PoolFIFO:                     o.PoolFIFO,
		PoolSize:                     o.PoolSize,
		MaxConcurrentDials:           o.MaxConcurrentDials,
		PoolTimeout:                  o.PoolTimeout,
		MinIdleConns:                 o.MinIdleConns,
		MaxIdleConns:                 o.MaxIdleConns,
		MaxActiveConns:               o.MaxActiveConns,
		ConnMaxIdleTime:              o.ConnMaxIdleTime,
		ConnMaxLifetime:              o.ConnMaxLifetime,
		ConnMaxLifetimeJitter:        o.ConnMaxLifetimeJitter,
		TLSConfig:                    o.TLSConfig,
		DisableIdentity:              o.DisableIdentity,
		DisableIndentity:             o.DisableIndentity,
		IdentitySuffix:               o.IdentitySuffix,
		UnstableResp3:                o.UnstableResp3,
		AutoPipelineOptions:          o.AutoPipelineOptions,
	}
}

type universalQuery struct {
	q   url.Values
	err error
}

func (p *universalQuery) has(name string) bool { return len(p.q[name]) > 0 }

func (p *universalQuery) string(name string) string {
	vs := p.q[name]
	if len(vs) == 0 {
		return ""
	}
	delete(p.q, name)
	return vs[len(vs)-1]
}

func (p *universalQuery) int(name string) int {
	s := p.string(name)
	if s == "" {
		return 0
	}
	i, err := strconv.Atoi(s)
	if err != nil && p.err == nil {
		p.err = fmt.Errorf("redisx: invalid %s number: %w", name, err)
	}
	return i
}

func (p *universalQuery) duration(name string) time.Duration {
	s := p.string(name)
	if s == "" {
		return 0
	}
	if i, err := strconv.Atoi(s); err == nil {
		if i <= 0 {
			return -1
		}
		return time.Duration(i) * time.Second
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		if p.err == nil {
			p.err = fmt.Errorf("redisx: invalid %s duration: %w", name, err)
		}
		return 0
	}
	if d <= 0 {
		return -1
	}
	return d
}

func (p *universalQuery) bool(name string) bool {
	switch s := p.string(name); s {
	case "true", "1":
		return true
	case "false", "0", "":
		return false
	default:
		if p.err == nil {
			p.err = fmt.Errorf("redisx: invalid %s boolean: expected true/false/1/0, got %q", name, s)
		}
		return false
	}
}

func (p *universalQuery) remaining() []string {
	if len(p.q) == 0 {
		return nil
	}
	keys := make([]string, 0, len(p.q))
	for k := range p.q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// applyUniversalQuery parses the same connection/pool parameters go-redis
// accepts in redis:// URLs, plus sentinel-specific query parameters, and
// rejects unknown parameters instead of silently ignoring them.
func applyUniversalQuery(u *url.URL, out *redis.UniversalOptions, sentinel bool) error {
	p := &universalQuery{q: u.Query()}
	if p.has("db") {
		out.DB = p.int("db")
	}
	out.Protocol = p.int("protocol")
	out.ClientName = p.string("client_name")
	out.MaxRetries = p.int("max_retries")
	out.MinRetryBackoff = p.duration("min_retry_backoff")
	out.MaxRetryBackoff = p.duration("max_retry_backoff")
	out.DialTimeout = p.duration("dial_timeout")
	out.ReadTimeout = p.duration("read_timeout")
	out.WriteTimeout = p.duration("write_timeout")
	out.PoolFIFO = p.bool("pool_fifo")
	out.PoolSize = p.int("pool_size")
	out.PoolTimeout = p.duration("pool_timeout")
	out.MinIdleConns = p.int("min_idle_conns")
	out.MaxIdleConns = p.int("max_idle_conns")
	out.MaxActiveConns = p.int("max_active_conns")
	out.MaxConcurrentDials = p.int("max_concurrent_dials")
	if p.has("conn_max_idle_time") {
		out.ConnMaxIdleTime = p.duration("conn_max_idle_time")
	} else {
		out.ConnMaxIdleTime = p.duration("idle_timeout")
	}
	if p.has("conn_max_lifetime") {
		out.ConnMaxLifetime = p.duration("conn_max_lifetime")
	} else {
		out.ConnMaxLifetime = p.duration("max_conn_age")
	}
	if p.has("conn_max_lifetime_jitter") {
		out.ConnMaxLifetimeJitter = p.duration("conn_max_lifetime_jitter")
		if out.ConnMaxLifetimeJitter > out.ConnMaxLifetime {
			out.ConnMaxLifetimeJitter = out.ConnMaxLifetime
		}
	}
	if out.TLSConfig != nil && p.has("skip_verify") {
		out.TLSConfig.InsecureSkipVerify = p.bool("skip_verify")
	}
	if sentinel {
		if p.has("master_name") {
			out.MasterName = p.string("master_name")
		}
		if p.has("sentinel_username") {
			out.SentinelUsername = p.string("sentinel_username")
		}
		if p.has("sentinel_password") {
			out.SentinelPassword = p.string("sentinel_password")
		}
	}
	if p.err != nil {
		return p.err
	}
	if rem := p.remaining(); len(rem) > 0 {
		return fmt.Errorf("redisx: unexpected option: %s", strings.Join(rem, ", "))
	}
	return nil
}

func splitHosts(host string) ([]string, error) {
	var out []string
	for _, h := range strings.Split(host, ",") {
		if h = strings.TrimSpace(h); h != "" {
			out = append(out, h)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("redisx: cluster/sentinel URL requires at least one host")
	}
	return out, nil
}

var multiHostSchemes = map[string]bool{
	"redis+cluster": true, "rediss+cluster": true,
	"redis+sentinel": true, "rediss+sentinel": true,
}

// firstHostURL rewrites a multi-host URL down to its first address for
// url.Parse: Go < 1.27 rejects comma-separated hosts in the authority
// (RFC 3986 has no multi-host form; Go 1.27 relaxed url.Parse to accept
// them). The untouched host list is returned separately so cluster and
// sentinel URLs behave identically on every supported Go version.
func firstHostURL(raw string) (single, hostList string, multi bool) {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || !multiHostSchemes[scheme] {
		return raw, "", false
	}
	authority, tail := rest, ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority, tail = rest[:i], rest[i:]
	}
	if !strings.Contains(authority, ",") {
		return raw, "", false
	}
	credentials, hosts := "", authority
	if j := strings.LastIndex(authority, "@"); j >= 0 {
		credentials, hosts = authority[:j+1], authority[j+1:]
	}
	first, _, _ := strings.Cut(hosts, ",")
	return scheme + "://" + credentials + first + tail, hosts, true
}
