package traywin

import (
	"encoding/binary"
	"encoding/xml"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/require"
)

func TestTaskXML(t *testing.T) {
	exe := `C:\Папка & tools\agent.exe`
	raw := taskXML(exe, "S-1-5-21-1-2-3-1001")

	var task struct {
		TriggerUser string `xml:"Triggers>LogonTrigger>UserId"`
		User        string `xml:"Principals>Principal>UserId"`
		RunLevel    string `xml:"Principals>Principal>RunLevel"`
		TimeLimit   string `xml:"Settings>ExecutionTimeLimit"`
		Command     string `xml:"Actions>Exec>Command"`
	}
	_, body, ok := strings.Cut(raw, "?>")
	require.True(t, ok)
	require.NoError(t, xml.Unmarshal([]byte(body), &task))
	require.Equal(t, exe, task.Command)
	require.Equal(t, "S-1-5-21-1-2-3-1001", task.TriggerUser)
	require.Equal(t, "S-1-5-21-1-2-3-1001", task.User)
	require.Equal(t, "LeastPrivilege", task.RunLevel)
	require.Equal(t, "PT0S", task.TimeLimit)
}

func TestUTF16File(t *testing.T) {
	b := utf16File("Aж")
	require.Equal(t, []byte{0xFF, 0xFE}, b[:2])
	var u []uint16
	for i := 2; i < len(b); i += 2 {
		u = append(u, binary.LittleEndian.Uint16(b[i:]))
	}
	require.Equal(t, "Aж", string(utf16.Decode(u)))
}
