package commands

import (
	"fmt"
	"strings"
)

// fakeConn enregistre tous les writes pour assertions, et stocke le contexte
// que les handlers manipulent via SetContext/Context.
type fakeConn struct {
	addr   string
	ctx    any
	writes []string
	closed bool
}

func newFakeConn(addr string) *fakeConn {
	return &fakeConn{addr: addr}
}

func (c *fakeConn) WriteString(s string)     { c.writes = append(c.writes, "+"+s) }
func (c *fakeConn) WriteBulk(b []byte)       { c.writes = append(c.writes, "$"+string(b)) }
func (c *fakeConn) WriteBulkString(s string) { c.writes = append(c.writes, "$"+s) }
func (c *fakeConn) WriteInt(i int64)         { c.writes = append(c.writes, fmt.Sprintf(":%d", i)) }
func (c *fakeConn) WriteArray(n int)         { c.writes = append(c.writes, fmt.Sprintf("*%d", n)) }
func (c *fakeConn) WriteNull()               { c.writes = append(c.writes, "_") }
func (c *fakeConn) WriteError(msg string)    { c.writes = append(c.writes, "-"+msg) }
func (c *fakeConn) WriteMap(n int)           { c.writes = append(c.writes, fmt.Sprintf("%%%d", n)) }
func (c *fakeConn) WriteRaw(b []byte)        { c.writes = append(c.writes, "raw:"+string(b)) }
func (c *fakeConn) SetContext(v any)         { c.ctx = v }
func (c *fakeConn) Context() any             { return c.ctx }
func (c *fakeConn) RemoteAddr() string       { return c.addr }
func (c *fakeConn) Close() error             { c.closed = true; return nil }

// transcript renvoie les writes dans l'ordre, séparés par "|" pour faciliter
// les assertions sur l'ordre exact.
func (c *fakeConn) transcript() string { return strings.Join(c.writes, "|") }
