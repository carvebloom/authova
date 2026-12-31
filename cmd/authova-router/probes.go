package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"fmt"
	"net"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/valkey-io/valkey-go"
)

type vote struct {
	observer   string
	leader     string
	generation string
	writable   bool
}

type probes struct {
	cfg       config
	databases []*sql.DB
	sentinel  [3]peer
	data      peer
	created   atomic.Uint64
}

func newProbes(c config, pool *x509.CertPool) (*probes, error) {
	password, tc, err := c.Monitor.load(pool)
	if err != nil {
		return nil, err
	}
	p := &probes{cfg: c}
	if c.Kind == "valkey" {
		for i := range p.sentinel {
			p.sentinel[i].opts = options(c.Monitor.User, password, tc)
		}
		password, tc, err = c.DataMonitor.load(pool)
		if err != nil {
			return nil, err
		}
		p.data.opts = options(c.DataMonitor.User, password, tc)
		return p, nil
	}
	for _, addr := range c.Observers {
		cfg := mysql.NewConfig()
		cfg.User, cfg.Passwd, cfg.Net, cfg.Addr, cfg.TLS = c.Monitor.User, password, "tcp", addr, tc.Clone()
		cfg.Timeout = c.Policy.mysqlDialBudget()
		connector, e := mysql.NewConnector(cfg)
		if e != nil {
			p.close()
			return nil, e
		}
		db := sql.OpenDB(connector)
		db.SetMaxOpenConns(1)
		p.databases = append(p.databases, db)
	}
	return p, nil
}

func (p *probes) close() {
	for i := range p.sentinel {
		p.sentinel[i].close()
	}
	p.data.close()
	for _, db := range p.databases {
		db.Close()
	}
}

// Only ONLINE members of the configured single-primary group can vote.
// A writable minority (or an unjoined server) cannot nominate itself.
func mysqlVote(ctx context.Context, db *sql.DB, group string) vote {
	const q = `SELECT @@server_uuid, leader.MEMBER_ID, stats.VIEW_ID,
 NOT (@@global.read_only OR @@global.super_read_only)
 FROM performance_schema.replication_group_members self
 JOIN performance_schema.replication_group_members leader ON leader.MEMBER_ROLE='PRIMARY'
 JOIN performance_schema.replication_group_member_stats stats ON stats.MEMBER_ID=self.MEMBER_ID
 WHERE self.MEMBER_ID=@@server_uuid AND self.MEMBER_STATE='ONLINE'
 AND leader.MEMBER_STATE='ONLINE' AND @@global.group_replication_single_primary_mode=1
 AND @@global.group_replication_group_name=?
 AND @@global.group_replication_consistency ='BEFORE_ON_PRIMARY_FAILOVER'`
	var v vote
	if db.QueryRowContext(ctx, q, group).Scan(&v.observer, &v.leader, &v.generation, &v.writable) != nil {
		return vote{}
	}
	return v
}

func options(user, password string, tc *tls.Config) valkey.ClientOption {
	return valkey.ClientOption{Username: user, Password: password, TLSConfig: tc, ForceSingleClient: true,
		DisableRetry: true, DisableCache: true, Dialer: net.Dialer{Timeout: 250 * time.Millisecond}, ConnWriteTimeout: 300 * time.Millisecond}
}

// Each observer owns one lazy client. poll joins its goroutines before the
// next round. Never share a client between endpoints or retry a failed vote.
type peer struct {
	opts   valkey.ClientOption
	addr   string
	client valkey.Client
}

func (p *peer) close() {
	if p.client != nil {
		p.client.Close()
		p.client = nil
	}
}

func (p *peer) connect(addr string, count *atomic.Uint64) valkey.Client {
	if p.addr != addr {
		p.close()
	}
	if p.client == nil {
		opts := p.opts
		opts.InitAddress = []string{addr}
		c, err := valkey.NewClient(opts)
		if err != nil {
			return nil
		}
		count.Add(1)
		p.client = c
		p.addr = addr
	}
	return p.client
}

func sentinelVote(ctx context.Context, client valkey.Client, group string) vote {
	if client == nil {
		return vote{}
	}
	id, err := client.Do(ctx, client.B().Arbitrary("SENTINEL", "MYID").Build()).ToString()
	if err != nil {
		return vote{}
	}
	m, err := client.Do(ctx, client.B().Arbitrary("SENTINEL", "MASTER", group).Build()).AsStrMap()
	if err != nil || m["name"] != group || m["flags"] != "master" || m["role-reported"] != "master" || m["quorum"] != "2" {
		return vote{}
	}
	if _, err = strconv.ParseUint(m["config-epoch"], 10, 64); err != nil {
		return vote{}
	}
	return vote{observer: id, leader: net.JoinHostPort(m["ip"], m["port"]), generation: m["config-epoch"]}
}

func master(ctx context.Context, client valkey.Client) bool {
	if client == nil {
		return false
	}
	a, err := client.Do(ctx, client.B().Arbitrary("ROLE").Build()).ToArray()
	if err != nil || len(a) == 0 {
		return false
	}
	role, err := a[0].ToString()
	return err == nil && role == "master"
}

func (c config) choose(votes [3]vote) destination {
	seen := map[string]bool{}
	for _, v := range votes {
		if c.Kind == "mysql" && v.writable && v.observer != v.leader {
			return destination{}
		}
		if v.observer != "" && seen[v.observer] {
			return destination{}
		}
		seen[v.observer] = true
	}
	for i, v := range votes {
		if v.observer == "" || v.leader == "" || v.generation == "" {
			continue
		}
		count := 0
		for _, other := range votes {
			if other.observer != "" && other.leader == v.leader && other.generation == v.generation {
				count++
			}
		}
		if count < 2 {
			continue
		}
		if c.Kind == "mysql" {
			if v.observer == v.leader && v.writable {
				// A secondary joining changes the view but need not interrupt writes.
				return destination{c.Observers[i], v.leader}
			}
		} else if slices.Contains(c.Targets, v.leader) {
			epoch, err := strconv.ParseUint(v.generation, 10, 64)
			if err != nil {
				return destination{}
			}
			identity := sha256.Sum256([]byte(c.Group + "/" + v.leader))
			return destination{v.leader, fmt.Sprintf("%016x%x", epoch, identity)}
		}
	}
	return destination{}
}

func (p *probes) poll(ctx context.Context) (destination, string) {
	var votes [3]vote
	var wg sync.WaitGroup
	for i, addr := range p.cfg.Observers {
		wg.Go(func() {
			if p.cfg.Kind == "mysql" {
				votes[i] = mysqlVote(ctx, p.databases[i], p.cfg.Group)
			} else {
				peer := &p.sentinel[i]
				votes[i] = sentinelVote(ctx, peer.connect(addr, &p.created), p.cfg.Group)
				if votes[i].observer == "" {
					peer.close()
				}
			}
		})
	}
	wg.Wait()
	next := p.cfg.choose(votes)
	if next.address == "" {
		p.data.close()
		valid := 0
		for _, v := range votes {
			if v.observer != "" {
				valid++
			}
		}
		if valid < 2 {
			return destination{}, "insufficient_votes"
		}
		return destination{}, "unconfirmed_writer"
	}
	if p.cfg.Kind == "valkey" && !master(ctx, p.data.connect(next.address, &p.created)) {
		p.data.close()
		return destination{}, "role_unconfirmed"
	}
	return next, "ready"
}
