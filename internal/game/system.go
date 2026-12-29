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
	Designation  string
	Name         string
	Kind         BodyKind
	Type         string
	AU           float64
	AUOuter      float64
	Moons        int
	Habitable    bool
	Scanned      bool
	Density      string
	Resources    [][2]string // resource and its level, in a stable order
	Salvage      int
	SalvageSites []string // designations, for the sites the API names
}

// Location is what GET /v1/locations/{code} adds for one body: physical facts, life, moons, resource sites,
// your devices and stock there, and any mission. Facts are already labelled for display, in order.
type Location struct {
	Code      string
	Facts     [][2]string
	Tags      []string
	LifeStage string
	Scarcity  [][2]string // belts: resource and scarcity, scarce → rich
	Density   string
	Moons     []Moon
	Sites     []Site
	Devices   []Device
	Stock     map[string]int
	Mission   *Mission
}

type Moon struct {
	Designation string
	Type        string
	Scanned     bool
}

// Site is one resource or salvage site at a location: what it is and what is left, per resource.
type Site struct {
	Code      string
	Kind      string // salvage type in words, such as "wrecked relay"; empty for plain resource sites
	Resources []SiteResource
}

// SiteResource is what is left of one resource at a site: Amount as the API lets us write it
// ("60/120", "72%", "high"), and Left as a fraction for gauges, or Unknown.
type SiteResource struct {
	Resource string
	Amount   string
	Left     float64
}
