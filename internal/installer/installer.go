package installer

const DefaultDir = "/opt/prodashboard"

type Options struct {
	Dir         string
	Addr        string
	NoAutostart bool
}
