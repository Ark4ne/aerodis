package server

import (
	"net"
	"os"
)

// notifySystemd envoie un message au socket unix exposé par systemd via la
// variable d'environnement NOTIFY_SOCKET. Renvoie false si pas de socket
// (process lancé hors systemd ou Type != notify).
//
// On évite la dépendance à github.com/coreos/go-systemd : le protocole est
// trivial — un datagramme unix avec une payload texte par ligne (cf.
// sd_notify(3)). Ce code reste un no-op silencieux quand inexécuté sous
// systemd, donc safe en dev.
func notifySystemd(state string) bool {
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return false
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{
		Name: socket,
		Net:  "unixgram",
	})
	if err != nil {
		return false
	}
	defer conn.Close()
	_, err = conn.Write([]byte(state))
	return err == nil
}
