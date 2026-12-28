package world

import "github.com/WillBeebe/nectere/v2/cogitamus/recall"

// Personal returns a fresh fictional journal for a listener in speakers.IDs
// order. The journal has 90 current facts plus earlier observations. All
// observations are local, with no peer attribution or borrowed trust.
// An index outside the roster returns an empty bank.
func Personal(index int) recall.Bank {
	if index < 0 || index >= len(households) {
		return recall.Bank{}
	}
	p := &households[index]
	var b recall.Bank
	record := func(e recall.Edge) {
		b.Next++
		// Start on 1 Jan 2025 UTC. A fixed clock makes comparisons reproducible.
		b.Log = append(b.Log, recall.Fact{ID: b.Next, Edge: e, At: 1735689600 + int64(b.Next)*3600})
	}
	place := func(subject, verb, object string) {
		record(recall.Edge{Subject: subject, Verb: verb, Object: object})
	}

	// Record old locations first. Moving a container also moves its contents
	// when recall traces their current locations.
	place("keys", "with", p.people[0].name)
	place("wallet", "in", p.daily[1].holder)
	place("bicycle", "at", p.people[1].place)
	place("car", "at", p.people[3].place)
	place(p.daily[0].holder, "in", "car")
	place("keys", "in", p.daily[4].holder)

	// Familiar questions work in every household, while the tools, projects
	// and keepsakes below are specific to each listener.
	unpack := func(bin storage, items [5]string) {
		place(bin.holder, "in", bin.room)
		for _, item := range items {
			place(item, "in", bin.holder)
		}
	}
	for i, bin := range p.daily {
		unpack(bin, everyday[i])
	}
	for _, kit := range p.projects {
		unpack(storage{kit.holder, kit.room}, kit.items)
	}

	place("you", "at", p.home)
	record(recall.Edge{Subject: "you", Verb: "attribute", Detail: "job", Object: p.job})
	place("car", "at", p.parking)
	place("bicycle", "in", p.shed)
	place("dog", "at", p.home)
	place("boots", "in", p.daily[3].room)
	place("helmet", "in", p.shed)
	place("raincoat", "in", p.daily[0].room)

	// Each contact is holding something and plans to pass it on. Plans
	// occupy their own slots so they never overwrite current custody.
	relations := [...]string{"sister", "brother", "neighbor", "friend"}
	days := [...]string{"on Monday", "on Wednesday", "on Friday", "on Saturday"}
	for i, person := range p.people {
		record(recall.Edge{Subject: person.name, Verb: "relation", Object: "you", Detail: relations[i]})
		record(recall.Edge{Subject: person.name, Verb: "attribute", Detail: "favorite color", Object: person.color})
		place(person.name, "at", person.place)
		place(person.item, "with", person.name)
		next := p.people[(i+1)%len(p.people)]
		record(recall.Edge{Subject: person.item, Verb: "plan", Object: next.name, Detail: person.name, When: days[i]})
	}

	// Everyone saw the same truck. The majority remembers the station
	// as an earlier stop, while four listeners still place it there.
	switch {
	case index < 7:
		place("truck", "at", "warehouse")
		place("truck", "at", "train station")
		place("truck", "at", "loading dock")
	case index < 11:
		place("truck", "at", "fuel depot")
		place("truck", "at", "train station")
	default:
		place("truck", "at", "repair shop")
	}
	// No listener starts with the whole chain. The last group knows
	// neither link and has one more personal observation instead.
	switch {
	case index < 4:
		place("passport", "in", "travel bag")
	case index < 8:
		place("travel bag", "in", "safe")
	default:
		place("tent", "in", p.shed)
	}
	return b
}

type storage struct{ holder, room string }
type collection struct {
	holder, room string
	items        [5]string
}
type contact struct{ name, place, item, color string }
type household struct {
	id, job, home, parking, shed string
	daily                        [5]storage
	projects                     [5]collection
	people                       [4]contact
}

var everyday = [...][5]string{
	{"keys", "wallet", "earbuds", "bus pass", "sunglasses"},
	{"notebook", "pen", "ruler", "stamps", "envelopes"},
	{"coffee", "tea", "honey", "sugar", "salt"},
	{"gloves", "scarf", "flashlight", "hat", "umbrella"},
	{"phone", "watch", "glasses", "charger", "book"},
}

var households = [...]household{
	{
		id: "atlas", job: "photographer", home: "Cedar Cottage", parking: "Quarry Road", shed: "carriage house",
		daily: [5]storage{
			{"green bag", "mudroom"}, {"oak desk", "study"}, {"pine cupboard", "kitchen"},
			{"canvas trunk", "hallway"}, {"bedside drawer", "loft"},
		},
		projects: [5]collection{
			{"camera case", "studio", [5]string{"camera", "zoom lens", "light meter", "flash", "tripod"}},
			{"black cabinet", "darkroom", [5]string{"film", "tongs", "timer", "paper cutter", "developing tank"}},
			{"print box", "gallery", [5]string{"portraits", "landscapes", "contact sheets", "negatives", "proofs"}},
			{"climbing pack", "gear room", [5]string{"rope", "chalk", "harness", "carabiners", "climbing shoes"}},
			{"family album", "library", [5]string{"wedding photo", "postcard", "family tree", "baby pictures", "newspaper clipping"}},
		},
		people: [4]contact{
			{"Maya", "Hilltop Cafe", "photo album", "teal"}, {"Ben", "Birch Park", "skateboard", "red"},
			{"Dora", "Union Theater", "tickets", "violet"}, {"Cal", "Quartz Gallery", "framed print", "navy"},
		},
	},
	{
		id: "lumen", job: "baker", home: "Rose Terrace", parking: "Mill Street", shed: "garden shed",
		daily: [5]storage{
			{"red box", "foyer"}, {"writing desk", "parlor"}, {"glass cabinet", "pantry"},
			{"wicker chest", "porch"}, {"nightstand", "guest room"},
		},
		projects: [5]collection{
			{"baking drawer", "bakery", [5]string{"whisk", "rolling pin", "sieve", "bench scraper", "measuring cups"}},
			{"spice chest", "kitchen", [5]string{"cinnamon", "cardamom", "nutmeg", "cloves", "vanilla"}},
			{"decorating kit", "cake studio", [5]string{"piping tips", "icing spatula", "sprinkles", "cake comb", "food coloring"}},
			{"recipe binder", "breakfast nook", [5]string{"bread recipe", "icing notes", "pie crust recipe", "cake sketch", "menu"}},
			{"knitting basket", "sunroom", [5]string{"wool", "needles", "pattern", "stitch markers", "mittens"}},
		},
		people: [4]contact{
			{"June", "Pine Bakery", "muffins", "gold"}, {"Eli", "Seaside Market", "apples", "blue"},
			{"Nina", "Brook Farm", "milk", "pink"}, {"Lou", "Orchard Hall", "birthday cake", "amber"},
		},
	},
	{
		id: "nova", job: "naturalist", home: "Fern Lodge", parking: "North Trail", shed: "woodshed",
		daily: [5]storage{
			{"yellow backpack", "cabin"}, {"field chest", "office"}, {"camp locker", "cookhouse"},
			{"gear bin", "bunkhouse"}, {"wooden crate", "bedroom"},
		},
		projects: [5]collection{
			{"field pack", "ranger station", [5]string{"binoculars", "field guide", "compass", "canteen", "rain cover"}},
			{"sample case", "laboratory", [5]string{"bark samples", "pine cones", "moss", "lichen", "acorns"}},
			{"bird journal", "observation tower", [5]string{"nest sketches", "owl count", "migration chart", "feathers", "bird list"}},
			{"green crate", "greenhouse", [5]string{"fern pots", "tree labels", "twine", "seed trays", "mulch"}},
			{"river kit", "boathouse", [5]string{"water bottle", "dip net", "rubber boots", "sample jars", "towel"}},
		},
		people: [4]contact{
			{"Robin", "Willow Marsh", "bird recorder", "green"}, {"Sam", "Canyon Lookout", "trail map", "blue"},
			{"Dean", "Bear Creek", "fishing rod", "olive"}, {"Mira", "Oak Preserve", "telescope", "orchid"},
		},
	},
	{
		id: "orion", job: "pilot", home: "Skyline House", parking: "West Airfield", shed: "hangar",
		daily: [5]storage{
			{"blue jacket", "coat closet"}, {"metal desk", "den"}, {"white cupboard", "galley"},
			{"travel trunk", "attic"}, {"map drawer", "study"},
		},
		projects: [5]collection{
			{"flight case", "cockpit", [5]string{"headset", "flight log", "checklist", "radio", "pilot license"}},
			{"chart cabinet", "briefing room", [5]string{"route maps", "weather chart", "runway diagram", "flight plan", "fuel report"}},
			{"model kit", "workshop", [5]string{"propeller", "glue", "balsa wood", "decals", "model wings"}},
			{"star atlas", "observatory", [5]string{"moon chart", "eclipse dates", "sky map", "meteor notes", "star photos"}},
			{"camping box", "garage", [5]string{"lantern", "camp stove", "kettle", "matches", "sleeping pad"}},
		},
		people: [4]contact{
			{"Helen", "East Terminal", "boarding pass", "indigo"}, {"Jon", "River Airport", "suitcase", "orange"},
			{"Uma", "Sky Club", "model plane", "gray"}, {"Owen", "Summit Park", "kite", "red"},
		},
	},
	{
		id: "sage", job: "woodworker", home: "Maple House", parking: "Sawyer Lane", shed: "barn",
		daily: [5]storage{
			{"wooden bowl", "entryway"}, {"rolltop desk", "office"}, {"wall cabinet", "kitchen"},
			{"cedar chest", "mudroom"}, {"pine dresser", "bedroom"},
		},
		projects: [5]collection{
			{"tool chest", "woodshop", [5]string{"hammer", "chisel", "mallet", "hand plane", "saw"}},
			{"parts cabinet", "garage", [5]string{"nails", "screws", "hinges", "brackets", "handles"}},
			{"lumber rack", "mill", [5]string{"oak boards", "maple planks", "birch logs", "walnut scraps", "dowels"}},
			{"finishing tray", "studio", [5]string{"sandpaper", "brushes", "stain", "beeswax", "rags"}},
			{"carving case", "sunroom", [5]string{"wooden duck", "bird carving", "spoon blank", "leather apron", "gouges"}},
		},
		people: [4]contact{
			{"Ada", "Copper Mill", "rocking chair", "bronze"}, {"Cole", "Beacon Pier", "paddle", "teal"},
			{"Tara", "Larch Farm", "stool", "rose"}, {"Max", "Cedar School", "toy train", "green"},
		},
	},
	{
		id: "iris", job: "illustrator", home: "Wren Loft", parking: "Market Square", shed: "courtyard",
		daily: [5]storage{
			{"canvas tote", "art studio"}, {"blue drawer", "loft"}, {"corner cupboard", "breakfast nook"},
			{"linen basket", "laundry room"}, {"bedside basket", "bedroom"},
		},
		projects: [5]collection{
			{"paint box", "studio", [5]string{"watercolors", "palette", "brushes", "gouache", "sponge"}},
			{"pencil case", "classroom", [5]string{"charcoal", "eraser", "pastels", "sharpener", "pencils"}},
			{"portfolio", "gallery", [5]string{"book cover", "storyboard", "portrait", "city sketch", "flower study"}},
			{"poster tube", "print room", [5]string{"concert poster", "art prints", "street map", "tracing paper", "banner"}},
			{"sewing box", "dining room", [5]string{"thread", "pins", "fabric", "scissors", "thimble"}},
		},
		people: [4]contact{
			{"Anya", "Stone Gallery", "sketchbook", "lavender"}, {"Leo", "Civic Library", "picture book", "yellow"},
			{"Kim", "Swan Hall", "puppet", "crimson"}, {"Jay", "Bright Press", "manuscript", "ochre"},
		},
	},
	{
		id: "felix", job: "mechanic", home: "Depot Flat", parking: "Bridge Street", shed: "side garage",
		daily: [5]storage{
			{"black pouch", "workshop"}, {"steel cabinet", "back office"}, {"kitchen cabinet", "apartment"},
			{"sports locker", "garage"}, {"top drawer", "bedroom"},
		},
		projects: [5]collection{
			{"red toolbox", "service bay", [5]string{"wrench", "pliers", "screwdriver", "ratchet", "sockets"}},
			{"parts bin", "stockroom", [5]string{"bolts", "washers", "bearings", "spark plugs", "gaskets"}},
			{"service folder", "reception", [5]string{"receipts", "inspection report", "repair estimate", "warranty", "oil chart"}},
			{"bike kit", "basement", [5]string{"pump", "patches", "inner tube", "chain oil", "tire levers"}},
			{"record crate", "living room", [5]string{"jazz records", "concert program", "sheet music", "band photo", "liner notes"}},
		},
		people: [4]contact{
			{"Bea", "Walnut Garage", "jack", "silver"}, {"Tom", "Raceway Park", "racing suit", "green"},
			{"Gus", "Elm Motors", "tool belt", "black"}, {"Jen", "Garden Theater", "guitar", "red"},
		},
	},
	{
		id: "lyra", job: "violinist", home: "Opera Court", parking: "Academy Lane", shed: "bike room",
		daily: [5]storage{
			{"velvet purse", "dressing room"}, {"small desk", "music room"}, {"blue cupboard", "kitchen"},
			{"hall closet", "entryway"}, {"cherry dresser", "suite"},
		},
		projects: [5]collection{
			{"violin case", "practice room", [5]string{"violin", "bow", "rosin", "mute", "shoulder rest"}},
			{"music folder", "concert hall", [5]string{"sonata", "duet", "quartet score", "set list", "rehearsal schedule"}},
			{"tuning kit", "orchestra pit", [5]string{"tuner", "pitch pipe", "spare strings", "cleaning cloth", "tuning fork"}},
			{"wardrobe", "green room", [5]string{"concert dress", "black shoes", "brooch", "shawl", "earrings"}},
			{"dance bag", "studio", [5]string{"ballet shoes", "tights", "ribbons", "hairbrush", "leotard"}},
		},
		people: [4]contact{
			{"Clara", "Elm Conservatory", "metronome", "violet"}, {"Noah", "Royal Arcade", "flute", "brown"},
			{"Joy", "Beacon Hall", "music stand", "aqua"}, {"Ian", "Lake Pavilion", "songbook", "gold"},
		},
	},
	{
		id: "theo", job: "cartographer", home: "Ridge House", parking: "Summit Road", shed: "stone shed",
		daily: [5]storage{
			{"leather satchel", "map room"}, {"walnut desk", "study"}, {"oak cupboard", "scullery"},
			{"field locker", "mudroom"}, {"low cabinet", "loft"},
		},
		projects: [5]collection{
			{"survey case", "field office", [5]string{"tripod", "measuring tape", "rangefinder", "level", "marker flags"}},
			{"map cabinet", "library", [5]string{"world atlas", "contour map", "street plan", "coastal chart", "old globe"}},
			{"drafting kit", "studio", [5]string{"compass", "protractor", "triangle", "ink", "stencils"}},
			{"trail pack", "lodge", [5]string{"trekking poles", "water filter", "hiking boots", "whistle", "sleeping bag"}},
			{"rock box", "cellar", [5]string{"quartz", "granite", "slate", "sandstone", "fossils"}},
		},
		people: [4]contact{
			{"Ruth", "Valley Museum", "relief map", "maroon"}, {"Alex", "Stone Bridge", "survey pole", "orange"},
			{"Pia", "Beacon Hill", "walking stick", "cream"}, {"Ray", "Castle Peak", "altimeter", "blue"},
		},
	},
	{
		id: "mae", job: "gardener", home: "Lilac Cottage", parking: "Orchard Lane", shed: "potting shed",
		daily: [5]storage{
			{"ceramic dish", "sunroom"}, {"garden desk", "conservatory"}, {"painted cupboard", "kitchen"},
			{"green chest", "porch"}, {"white dresser", "bedroom"},
		},
		projects: [5]collection{
			{"garden basket", "greenhouse", [5]string{"trowel", "pruners", "hand rake", "bulbs", "plant tags"}},
			{"seed box", "potting room", [5]string{"pea seeds", "bean seeds", "sunflower seeds", "carrot seeds", "lettuce seeds"}},
			{"herb planter", "courtyard", [5]string{"mint", "sage", "basil", "thyme", "rosemary"}},
			{"harvest crate", "pantry", [5]string{"pears", "plums", "squash", "potatoes", "onions"}},
			{"flower press", "library", [5]string{"violets", "daisies", "poppies", "rose petals", "fern leaves"}},
		},
		people: [4]contact{
			{"Flora", "Tulip Farm", "watering can", "yellow"}, {"Dan", "Lime Grove", "wheelbarrow", "green"},
			{"Kate", "Cherry Market", "jam", "pink"}, {"Neil", "Rose Chapel", "bouquet", "blue"},
		},
	},
	{
		id: "finn", job: "sailor", home: "Harbor House", parking: "Marina Lot", shed: "boathouse",
		daily: [5]storage{
			{"orange dry bag", "cabin"}, {"chart drawer", "wheelhouse"}, {"pantry locker", "galley"},
			{"deck chest", "cockpit"}, {"bunk drawer", "forecastle"},
		},
		projects: [5]collection{
			{"deck locker", "sailboat", [5]string{"anchor", "mooring line", "fenders", "boat hook", "life jacket"}},
			{"navigation kit", "bridge", [5]string{"sextant", "compass", "charts", "signal flags", "tide table"}},
			{"tackle box", "skiff", [5]string{"hooks", "lures", "sinkers", "fishing line", "floats"}},
			{"sail chest", "loft", [5]string{"jib", "canvas", "sail needles", "reefing lines", "spare sail"}},
			{"shell basket", "porch", [5]string{"sea glass", "driftwood", "sand dollars", "coral", "scallop shells"}},
		},
		people: [4]contact{
			{"Grace", "South Pier", "oars", "coral"}, {"Luke", "Blue Marina", "dinghy", "navy"},
			{"Ed", "Bay Lighthouse", "fog horn", "red"}, {"Liv", "Harbor Club", "logbook", "white"},
		},
	},
	{
		id: "zara", job: "archivist", home: "Abbey Row", parking: "Museum Lane", shed: "coach house",
		daily: [5]storage{
			{"brass tray", "hall"}, {"library desk", "reading room"}, {"pantry cabinet", "kitchen"},
			{"oak chest", "cloakroom"}, {"night drawer", "bedroom"},
		},
		projects: [5]collection{
			{"archive box", "vault", [5]string{"letters", "diaries", "postcards", "family photos", "birth records"}},
			{"catalog drawer", "library", [5]string{"index cards", "book labels", "call numbers", "author list", "loan slips"}},
			{"binding kit", "workroom", [5]string{"book cloth", "paste", "bone folder", "waxed thread", "awl"}},
			{"display case", "museum", [5]string{"wax seal", "old coins", "pocket watch", "locket", "first edition"}},
			{"memory chest", "attic", [5]string{"quilt", "baby shoes", "wedding veil", "music box", "school uniform"}},
		},
		people: [4]contact{
			{"Ivy", "King Library", "rare book", "jade"}, {"Hugo", "Dale Manor", "family Bible", "purple"},
			{"Anne", "City Hall", "deed", "amber"}, {"Paul", "West College", "yearbook", "gray"},
		},
	},
}
