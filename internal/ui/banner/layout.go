package banner

const (
	Name         = "Capstan"
	TaglineRows  = 3
	VersionWidth = 18
)

var Taglines = [][]string{
	{"BUILD", "SELF-HEALING", "SYSTEMS"},
	{"RECONCILE", "ANYTHING"},
	{"AUTOMATE", "YOUR", "CLUSTER"},
	{"SHIP", "RELIABLE", "OPERATORS"},
}

func (d Drawing) Fits(lines []string) bool {
	if len(lines) > TaglineRows {
		return false
	}
	for _, line := range lines {
		if d.Tagline.Col+len(line)+1 > d.Cols {
			return false
		}
	}

	return true
}
