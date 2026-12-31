package webhandlers

import (
	"bytes"
	"encoding/json"
	"html/template"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/metrics"
)

func TestBoot_EmptyBeforeFirstTickAndWithoutSources(t *testing.T) {
	b := NewAPI(fakeSource{}, &fakeHist{}).Boot(time.Now())
	require.Nil(t, b.Snapshot)
	require.Nil(t, b.Settings)
	require.Nil(t, b.Energy)
}

func TestBoot_EmbedsIntoPageSafely(t *testing.T) {
	snap := metrics.Snapshot{Time: time.Now(), Host: &metrics.Host{OS: `</script><b>"x"`}}
	b := NewAPI(fakeSource{snap: snap}, &fakeHist{}).Boot(time.Now())
	require.NotNil(t, b.Snapshot)

	const open, end = `<script type="application/json" id="boot">`, `</script>`
	var out bytes.Buffer
	require.NoError(t, template.Must(template.New("p").Parse(open+"{{.}}"+end)).Execute(&out, b))
	require.Equal(t, 1, strings.Count(out.String(), "</script>"))

	var got struct {
		Snapshot metrics.Snapshot `json:"snapshot"`
	}
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(out.String(), open), end)), &got))
	require.Equal(t, snap.Host.OS, got.Snapshot.Host.OS)
}

func TestBoot_Version(t *testing.T) {
	api := NewAPI(fakeSource{}, &fakeHist{})
	api.SetAbout(About{Version: "v1.2.3"})
	require.Equal(t, "v1.2.3", api.Boot(time.Now()).Version)
}

type fakeCoreTypes []string

func (f fakeCoreTypes) CoreTypes() []string { return f }

func TestBoot_CoreLayout(t *testing.T) {
	api := NewAPI(fakeSource{}, &fakeHist{})
	require.Nil(t, api.Boot(time.Now()).Cores)
	api.SetCoreTypes(fakeCoreTypes{"P", "E"})
	require.Equal(t, []string{"P", "E"}, api.Boot(time.Now()).Cores)
}
