package astinfo

type CallableGen interface {
	GetName() string //generator的name，如servlet，prpc，restful等
	GenerateCommon(file *GenedFile)
	GenFilterCode(function *Function, file *GenedFile) string
	GenRouterCode(method *Method, file *GenedFile) string
}

var callableGens []CallableGen

// GeneratorState preserves the registered generators around isolated runs.
// It stores the callable, client, and project generator slices.
type GeneratorState struct {
	callable []CallableGen
	client   []ClientGen
	project  []ProjectGenerator
}

// SaveGenerators snapshots all registered generator lists.
// It returns a state that RestoreGenerators can apply after an isolated run.
func SaveGenerators() GeneratorState {
	return GeneratorState{
		callable: callableGens,
		client:   clientGens,
		project:  projectGenerators,
	}
}

// RestoreGenerators restores generator lists saved before an isolated run.
// It prevents test registration from leaking into later generation.
func RestoreGenerators(state GeneratorState) {
	callableGens = state.callable
	clientGens = state.client
	projectGenerators = state.project
}

//	{
//		&ServletGen{},
//		&prpcGen{},
//		&RestfulGen{},
//	}
func RegisterCallableGen(gen ...CallableGen) {
	callableGens = append(callableGens, gen...)
}
