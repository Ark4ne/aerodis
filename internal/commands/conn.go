package commands

import (
	"strconv"

	"github.com/tidwall/redcon"
)

// Conn est l'interface étroite consommée par les handlers. Elle masque
// volontairement les méthodes RESP avancées de redcon (Detach, Pipeline,
// NetConn) pour faciliter le mock en tests unitaires.
//
// WriteMap ajoute un en-tête RESP3 Map (`%<count>\r\n`) suivi des couples
// clé/valeur écrits par le handler. Pour un client RESP2, le handler doit
// écrire un Array de 2*N éléments à la place.
type Conn interface {
	WriteString(s string)
	WriteBulk(b []byte)
	WriteBulkString(s string)
	WriteInt(i int64)
	WriteArray(n int)
	WriteNull()
	WriteError(msg string)
	WriteMap(n int)
	WriteRaw(b []byte)
	SetContext(v any)
	Context() any
	RemoteAddr() string
	Close() error
}

// WrapRedconConn adapte un redcon.Conn vers notre interface Conn.
// L'adaptateur ajoute WriteMap (en-tête RESP3) que redcon n'expose pas
// nativement, et harmonise WriteInt sur int64.
func WrapRedconConn(c redcon.Conn) Conn {
	return redconConn{Conn: c}
}

type redconConn struct {
	redcon.Conn
}

func (c redconConn) WriteInt(i int64) {
	c.Conn.WriteInt64(i)
}

func (c redconConn) WriteMap(n int) {
	// En-tête RESP3 Map : `%<count>\r\n`. Le handler enchaîne ensuite n
	// paires (clé, valeur). On ne s'appuie que sur WriteRaw — pas de support
	// natif RESP3 dans redcon v1.
	buf := make([]byte, 0, 16)
	buf = append(buf, '%')
	buf = strconv.AppendInt(buf, int64(n), 10)
	buf = append(buf, '\r', '\n')
	c.Conn.WriteRaw(buf)
}
