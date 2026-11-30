package paper

// categoryNames are the full names of arXiv's categories
// (https://arxiv.org/category_taxonomy), for the card; a category missing
// here shows as its code.
var categoryNames = map[string]string{
	"cs.AI": "Artificial Intelligence", "cs.AR": "Hardware Architecture", "cs.CC": "Computational Complexity",
	"cs.CE": "Computational Engineering, Finance, and Science", "cs.CG": "Computational Geometry",
	"cs.CL": "Computation and Language", "cs.CR": "Cryptography and Security",
	"cs.CV": "Computer Vision and Pattern Recognition", "cs.CY": "Computers and Society",
	"cs.DB": "Databases", "cs.DC": "Distributed, Parallel, and Cluster Computing", "cs.DL": "Digital Libraries",
	"cs.DM": "Discrete Mathematics", "cs.DS": "Data Structures and Algorithms", "cs.ET": "Emerging Technologies",
	"cs.FL": "Formal Languages and Automata Theory", "cs.GL": "General Literature", "cs.GR": "Graphics",
	"cs.GT": "Computer Science and Game Theory", "cs.HC": "Human-Computer Interaction",
	"cs.IR": "Information Retrieval", "cs.IT": "Information Theory", "cs.LG": "Machine Learning",
	"cs.LO": "Logic in Computer Science", "cs.MA": "Multiagent Systems", "cs.MM": "Multimedia",
	"cs.MS": "Mathematical Software", "cs.NA": "Numerical Analysis", "cs.NE": "Neural and Evolutionary Computing",
	"cs.NI": "Networking and Internet Architecture", "cs.OH": "Other Computer Science", "cs.OS": "Operating Systems",
	"cs.PF": "Performance", "cs.PL": "Programming Languages", "cs.RO": "Robotics",
	"cs.SC": "Symbolic Computation", "cs.SD": "Sound", "cs.SE": "Software Engineering",
	"cs.SI": "Social and Information Networks", "cs.SY": "Systems and Control",
	"stat.AP": "Applications", "stat.CO": "Computation", "stat.ME": "Methodology", "stat.ML": "Machine Learning",
	"stat.OT": "Other Statistics", "stat.TH": "Statistics Theory",
	"eess.AS": "Audio and Speech Processing", "eess.IV": "Image and Video Processing",
	"eess.SP": "Signal Processing", "eess.SY": "Systems and Control",
	"math.AG": "Algebraic Geometry", "math.AP": "Analysis of PDEs", "math.CO": "Combinatorics",
	"math.DS": "Dynamical Systems", "math.FA": "Functional Analysis", "math.LO": "Logic",
	"math.NA": "Numerical Analysis", "math.NT": "Number Theory", "math.OC": "Optimization and Control",
	"math.PR": "Probability", "math.ST": "Statistics Theory", "math.IT": "Information Theory",
	"q-bio.NC": "Neurons and Cognition", "q-bio.QM": "Quantitative Methods",
	"q-fin.CP": "Computational Finance", "q-fin.ST": "Statistical Finance",
	"econ.EM": "Econometrics", "econ.GN": "General Economics", "econ.TH": "Theoretical Economics",
	"physics.comp-ph": "Computational Physics", "physics.data-an": "Data Analysis, Statistics and Probability",
	"physics.soc-ph": "Physics and Society", "quant-ph": "Quantum Physics", "hep-th": "High Energy Physics - Theory",
	"hep-ph": "High Energy Physics - Phenomenology", "hep-ex": "High Energy Physics - Experiment",
	"hep-lat": "High Energy Physics - Lattice", "gr-qc": "General Relativity and Quantum Cosmology",
	"astro-ph": "Astrophysics", "cond-mat": "Condensed Matter", "nlin": "Nonlinear Sciences",
	"cond-mat.dis-nn": "Disordered Systems and Neural Networks", "cond-mat.stat-mech": "Statistical Mechanics",
}

// Category is an arXiv category with its full name, when known.
type Category struct {
	Code string `json:"code"`
	Name string `json:"name,omitempty"`
}

func categoriesOf(codes []string) []Category {
	out := make([]Category, 0, len(codes))
	for _, c := range codes {
		out = append(out, Category{Code: c, Name: categoryNames[c]})
	}
	return out
}
