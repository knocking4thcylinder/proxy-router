package tun

import (
	"errors"
	"strings"
	"testing"
)

func TestMagicDNSResolver(t *testing.T) {
	const wifi = "resolver #1\n  nameserver[0] : 100.100.100.100\n  if_index : 13 (en0)\n"
	const other = "resolver #2\n  nameserver[0] : 1.1.1.1\n  if_index : 33 (utun10)\n"
	if hasMagicDNS(wifi + other) {
		t.Fatal("mixed DNS and interface from different resolvers")
	}
	for _, addr := range []string{"100.100.100.100", "fd7a:115c:a1e0::53"} {
		if !hasMagicDNS(wifi + strings.Replace(other, "1.1.1.1", addr, 1)) {
			t.Fatalf("missed tunnel resolver %s", addr)
		}
	}
}

func TestMagicDNSTransitions(t *testing.T) {
	const magic = "resolver #1\n nameserver[0] : 100.100.100.100\n if_index : 33 (utun10)\n domain : tail123.ts.net.\n"
	const primary = "<dictionary> {\n PrimaryService : WIFI\n}\n"
	const backup = "<dictionary> {\n Service : WIFI\n HadKey : 0\n}\n"
	b := dnsBackup{Service: "WIFI"}
	resolvers, saved := magic, ""
	var writes []string
	fakeTools(t, func(cmd string) (string, error) {
		switch cmd {
		case "scutil --dns":
			return resolvers, nil
		case "scutil <<show State:/Network/Global/IPv4\n":
			return primary, nil
		case "scutil <<show " + dnsBackupKey + "\n":
			return saved, nil
		case "scutil <<show " + tunDNSKey + "\n", "scutil <<show " + setupDNSKey("WIFI") + "\n":
			return "No such key", nil
		case "scutil <<" + backupScript(b):
			saved = backup
		case "scutil <<" + restoreDNSScript(b):
			saved = ""
		case "scutil <<" + tunDNSScript, "scutil <<" + applyDNSScript("WIFI"):
		default:
			return "", errors.New("unexpected command: " + cmd)
		}
		writes = append(writes, strings.TrimPrefix(cmd, "scutil <<"))
		return "", nil
	})
	check := func(want ...string) {
		t.Helper()
		writes = nil
		if err := syncDNS(); err != nil {
			t.Fatal(err)
		}
		wantCmds(t, &writes, want...)
	}
	check(tunDNSScript)
	resolvers = ""
	check(tunDNSScript, backupScript(b), applyDNSScript("WIFI"))
	resolvers = magic
	check(tunDNSScript, restoreDNSScript(b))
	check(tunDNSScript)
}

func TestGlobalMagicDNSRemovesCompetingResolver(t *testing.T) {
	const magic = "resolver #1\n nameserver[0] : 100.100.100.100\n" +
		"flags : Supplemental\n if_index : 33 (utun10)\n"
	const backup = "<dictionary> {\n Service : WIFI\n HadKey : 0\n}\n"
	const tun = "<dictionary> {\n ServerAddresses : <array> {\n  0 : 198.18.0.53\n }\n}\n"
	var saved = backup
	tunExists := true
	var writes []string
	fakeTools(t, func(cmd string) (string, error) {
		switch cmd {
		case "scutil --dns":
			return magic, nil
		case "scutil <<show " + tunDNSKey + "\n":
			if tunExists {
				return tun, nil
			}
			return "No such key\n", nil
		case "scutil <<show " + dnsBackupKey + "\n":
			return saved, nil
		case "scutil <<remove " + tunDNSKey + "\n":
			tunExists = false
		case "scutil <<" + restoreDNSScript(dnsBackup{Service: "WIFI"}):
			saved = ""
		default:
			return "", errors.New("unexpected command: " + cmd)
		}
		writes = append(writes, strings.TrimPrefix(cmd, "scutil <<"))
		return "", nil
	})
	if err := syncDNS(); err != nil {
		t.Fatal(err)
	}
	wantCmds(t, &writes, "show "+tunDNSKey+"\n", "remove "+tunDNSKey+"\n", "show "+dnsBackupKey+"\n", restoreDNSScript(dnsBackup{Service: "WIFI"}))
	writes = nil
	if err := syncDNS(); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 1 || writes[0] != "show "+tunDNSKey+"\n" {
		t.Fatalf("repeated global sync wrote %q", writes)
	}
}
