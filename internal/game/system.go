package game

// System is one star system as the API reports it, with bodies ordered outwards from the star.
type System struct {
	Star        string
	Name        string
	Spectral    string
	TempK       int
	HabInner    float64
	HabOuter    float64
	Scanned     bool
	EntryPoint  string
	Life        bool
	MiningBonus float64
	Bodies      []Body
	Stations    []string
	Shops       []string
	Events      []string
}

type BodyKind string

const (
	Planet BodyKind = "planet"
	Belt   BodyKind = "belt"
	Kuiper BodyKind = "kuiper"
	Oort   BodyKind = "oort"
)

// Body is anything on the orbit line; belts span AU to AUOuter, the rest sit at AU.
type Body struct {
	Designation string
	Name        string
	Kind        BodyKind
	Type        string
	AU          float64
	AUOuter     float64
	Moons       int
	Habitable   bool
	Scanned     bool
	Density     string
	Resources   [][2]string // resource and its level, in a stable order
	Salvage     int
}
