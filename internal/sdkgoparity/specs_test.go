package sdkgoparity

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
)

// The paths of the two specs, relative to this package.
const (
	cliV1SpecPath  = "../../.codegen/cli.json"
	climodSpecPath = "../../.codegen/climod/.codegen/cli.json"
)

// cliV1Spec holds the parts of cli_v1's cli.json that the harness reads.
type cliV1Spec struct {
	Commands struct {
		Services []*cliV1Service `json:"services"`
	} `json:"commands"`
}

type cliV1Service struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	IsAccounts      bool           `json:"is_accounts"`
	HasParent       bool           `json:"has_parent"`
	ParentServiceID string         `json:"parent_service_id"`
	Methods         []*cliV1Method `json:"methods"`
}

type cliV1Method struct {
	Name string `json:"name"`
	Verb string `json:"verb"`
	Path string `json:"path"`
}

// climodSpec holds climod's cli.json, which describes sdk-go.
type climodSpec struct {
	Schemas map[string]*climodSchema `json:"schemas"`
	Enums   map[string]*climodEnum   `json:"enums"`
	Methods map[string]*climodMethod `json:"methods"`
}

type climodSchema struct {
	Fields map[string]*climodField `json:"fields"`
}

type climodField struct {
	Go           string `json:"go"`
	OneofVariant string `json:"oneof_variant"`
	Type         string `json:"type"`
	Items        string `json:"items"`
	Int64        bool   `json:"int64"`
	Ref          string `json:"ref"`
	Enum         string `json:"enum"`
}

type climodEnum struct {
	Values []struct {
		Wire string `json:"wire"`
	} `json:"values"`
}

type climodMethod struct {
	Verb         string   `json:"verb"`
	Path         string   `json:"path"`
	JoinKey      string   `json:"join_key"`
	PathParams   []string `json:"path_params"`
	QueryParams  []string `json:"query_params"`
	Body         string   `json:"body"`
	Package      string   `json:"package"`
	Method       string   `json:"method"`
	Request      string   `json:"request"`
	Response     string   `json:"response"`
	RequestJSON  bool     `json:"request_json"`
	ResponseJSON bool     `json:"response_json"`
	Pagination   *struct {
		Iterator string `json:"iterator"`
		Item     string `json:"item"`
	} `json:"pagination"`
	LongRunningOperation *climodWaiter `json:"long_running_operation"`
	Wait                 *climodWaiter `json:"wait"`
}

type climodWaiter struct {
	Type   string `json:"type"`
	Result string `json:"result"`
}

func readSpec(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

// pathParamPattern matches one path parameter with its segment pattern, if any, as climod's
// join key does (deco/genkit/rendering/climod/clijson.go).
var pathParamPattern = regexp.MustCompile(`\{[^}=]*(=[^}]*)?\}`)

// joinKey is the key that climod gives each method, applied to a cli_v1 method's verb and
// path: the parameter names are left out and their segment patterns kept.
func joinKey(verb, path string) string {
	return verb + " " + pathParamPattern.ReplaceAllString(path, "{${1}}")
}

// pair is a cli_v1 method and the climod method with the same join key, if any.
type pair struct {
	service   *cliV1Service
	parent    *cliV1Service
	method    *cliV1Method
	climodKey string
	climod    *climodMethod
}

// name is the cli_v1 method's name, such as "compute.ClusterPolicies.Get".
func (p *pair) name() string {
	return p.service.ID + "." + p.method.Name
}

// pairMethods pairs every cli_v1 method with the climod method of the same join key, in
// cli_v1's order.
func pairMethods(v1 *cliV1Spec, mod *climodSpec) []*pair {
	byKey := map[string][]string{}
	for key, m := range mod.Methods {
		byKey[m.JoinKey] = append(byKey[m.JoinKey], key)
	}
	byID := map[string]*cliV1Service{}
	for _, s := range v1.Commands.Services {
		byID[s.ID] = s
	}
	var pairs []*pair
	for _, s := range v1.Commands.Services {
		for _, m := range s.Methods {
			p := &pair{service: s, method: m}
			if s.HasParent {
				p.parent = byID[s.ParentServiceID]
			}
			keys := byKey[joinKey(m.Verb, m.Path)]
			slices.Sort(keys)
			// climod gives two methods one key only when their routes differ in nothing
			// but a parameter's name, which cli_v1 can't hold as two operations either.
			if len(keys) > 0 {
				p.climodKey = keys[0]
				p.climod = mod.Methods[keys[0]]
			}
			pairs = append(pairs, p)
		}
	}
	return pairs
}
