package clusterpolicy

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/structs/structpath"
)

// Element is the part of a cluster policy element that materializes a value. The backend
// supports more element types, but only these fields supply one: "fixed" elements set Value,
// every limiting type ("allowlist", "blocklist", "regex", "range", "unlimited") may carry
// DefaultValue. "forbidden" only rejects.
// https://docs.databricks.com/aws/en/admin/clusters/policy-definition
type Element struct {
	Type         string `json:"type"`
	Value        any    `json:"value"`
	DefaultValue any    `json:"defaultValue"`
}

// Definition maps policy attribute paths (e.g. "spark_version", "custom_tags.CostCenter")
// to their elements.
type Definition map[string]Element

// ParseDefinition decodes a policy definition. Numbers stay json.Number so integer and
// float literals compare exactly against typed cluster fields.
func ParseDefinition(definition string) (Definition, error) {
	decoder := json.NewDecoder(strings.NewReader(definition))
	decoder.UseNumber()
	var result Definition
	if err := decoder.Decode(&result); err != nil {
		return nil, err
	}
	return result, nil
}

// EffectiveValue returns the value the element materializes into a spec that omits the
// attribute, or nil if it supplies none. "fixed" applies whether or not the request sets
// apply_policy_default_values, "defaultValue" only when it does. Pinned against a real
// workspace by acceptance/bundle/resources/jobs/cluster_policy (fixed_addition, default_flag).
func (e Element) EffectiveValue(applyDefaults bool) any {
	if e.Type == "fixed" {
		return e.Value
	}
	if applyDefaults {
		return e.DefaultValue
	}
	return nil
}

// ValueEquals compares a decoded policy value with a cluster field value. Numbers compare
// by the field's type, and string fields such as spark_conf entries match the literal of a
// JSON number or boolean.
func ValueEquals(policyValue, value any) bool {
	switch policyValue := policyValue.(type) {
	case json.Number:
		switch value := value.(type) {
		case string:
			return value == policyValue.String()
		case int64:
			i, err := policyValue.Int64()
			return err == nil && i == value
		case float64:
			f, err := policyValue.Float64()
			return err == nil && f == value
		}
		return false
	case bool:
		if value, ok := value.(string); ok {
			return value == strconv.FormatBool(policyValue)
		}
	}
	return reflect.DeepEqual(policyValue, value)
}

// IsPolicyValue reports whether the policy, not the user, determines the value of the
// cluster attribute at path, a path relative to the cluster spec. A fixed element
// determines the field whatever its current value, because the backend rejects any other
// value; other elements only when apply_policy_default_values is set and value equals
// their defaultValue. This is a filtering predicate, not validation: true for a fixed
// element does not mean value equals the element's value. The policy language's
// log-delivery aliases are translated, and indexed rules take precedence over wildcards.
// https://docs.databricks.com/aws/en/admin/clusters/policy-definition
//
// Unlike PolicyValueType, a DATA_SECURITY_MODE_AUTO default does not supply the mode the
// backend picked for it: config-remote-sync, which uses this, keeps such a mode.
func (d Definition) IsPolicyValue(path *structpath.PathNode, value any, applyDefaults bool) bool {
	_, ok := d.element(path, applyDefaults).policyValueType(attributeOf(path), value, applyDefaults, false)
	return ok
}

// Element types PolicyValueType reports.
const (
	ValueTypeFixed   = "fixed"
	ValueTypeDefault = "default"
)

// PolicyValueType is IsPolicyValue for the plan, which also says which kind of element
// determines the value: ValueTypeFixed or ValueTypeDefault. Any mode the backend picks for
// DATA_SECURITY_MODE_AUTO counts as the policy's.
func (d Definition) PolicyValueType(path *structpath.PathNode, value any, applyDefaults bool) (string, bool) {
	return d.element(path, applyDefaults).policyValueType(attributeOf(path), value, applyDefaults, true)
}

// ConflictsWithFixedValue reports whether the attribute at path has a fixed element whose
// value is not value. The backend rejects such a value on a new cluster, but changing a
// policy does not rewrite existing job settings, so a job can keep a value an earlier version
// of the policy fixed.
func (d Definition) ConflictsWithFixedValue(path *structpath.PathNode, value any, applyDefaults bool) bool {
	element := d.element(path, applyDefaults)
	return element.Type == "fixed" && !attributeValueEquals(attributeOf(path), element.Value, value, true)
}

// IsDataSecurityModeAlias reports whether a cluster reporting the access mode reported has
// the mode configured, which the backend stores under another name: DATA_SECURITY_MODE_STANDARD
// as USER_ISOLATION, DATA_SECURITY_MODE_DEDICATED as SINGLE_USER, and, when auto is set,
// DATA_SECURITY_MODE_AUTO as either.
// https://docs.databricks.com/api/workspace/clusters/create#data_security_mode
func IsDataSecurityModeAlias(configured, reported string, auto bool) bool {
	switch configured {
	case "DATA_SECURITY_MODE_STANDARD":
		return reported == "USER_ISOLATION"
	case "DATA_SECURITY_MODE_DEDICATED":
		return reported == "SINGLE_USER"
	case "DATA_SECURITY_MODE_AUTO":
		return auto && (reported == "SINGLE_USER" || reported == "USER_ISOLATION")
	}
	return false
}

// attributeValueEquals is ValueEquals that also matches a cluster's data_security_mode
// against the alias the policy names.
func attributeValueEquals(attribute string, policyValue, value any, auto bool) bool {
	if ValueEquals(policyValue, value) {
		return true
	}
	if attribute != "data_security_mode" {
		return false
	}
	configured, _ := policyValue.(string)
	reported, _ := value.(string)
	return IsDataSecurityModeAlias(configured, reported, auto)
}

func attributeOf(path *structpath.PathNode) string {
	indexed, _ := attributes(path)
	return indexed
}

// ElementChanged reports whether d has another element for the attribute at path than
// previous, an earlier definition of the same policy.
func (d Definition) ElementChanged(path *structpath.PathNode, applyDefaults bool, previous Definition) bool {
	return !reflect.DeepEqual(d.element(path, applyDefaults), previous.element(path, applyDefaults))
}

// element returns the element that applies to the attribute at path, or the zero Element.
func (d Definition) element(path *structpath.PathNode, applyDefaults bool) Element {
	indexed, wildcard := attributes(path)
	if indexed == "cluster_log_conf.s3.region" {
		return d["cluster_log_conf.region"]
	}
	if storage, ok := strings.CutPrefix(indexed, "cluster_log_conf."); ok && strings.HasSuffix(storage, ".destination") {
		storage = strings.ToUpper(strings.TrimSuffix(storage, ".destination"))
		logType := d["cluster_log_conf.type"].EffectiveValue(applyDefaults)
		if !ValueEquals(logType, storage) {
			return Element{}
		}
		return d["cluster_log_conf.path"]
	}
	element, ok := d[indexed]
	if !ok {
		element = d[wildcard]
	}
	return element
}

// ResolvesSparkVersion reports whether the policy supplies a spark_version such as
// auto:latest-lts, which the backend resolves to a concrete version and stores, so the stored
// version cannot be told apart from one a user picked. It also returns the type of the
// element that supplies it.
// https://docs.databricks.com/aws/en/admin/clusters/policy-definition#spark-version
func (d Definition) ResolvesSparkVersion(applyDefaults bool) (string, bool) {
	element := d["spark_version"]
	version, ok := element.EffectiveValue(applyDefaults).(string)
	if !ok || !strings.HasPrefix(version, "auto:") {
		return "", false
	}
	if element.Type == "fixed" {
		return ValueTypeFixed, true
	}
	return ValueTypeDefault, true
}

// SuppliesMLRuntime is ResolvesSparkVersion for an ML version such as auto:latest-ml. On a
// CLASSIC_PREVIEW cluster that omits spark_version, the backend stores the resolved version
// without "-ml" and sets use_ml_runtime: true instead, as reported in
// https://github.com/databricks/cli/issues/9573.
func (d Definition) SuppliesMLRuntime(applyDefaults bool) (string, bool) {
	valueType, ok := d.ResolvesSparkVersion(applyDefaults)
	version, _ := d["spark_version"].EffectiveValue(applyDefaults).(string)
	if !ok || !strings.HasSuffix(version, "-ml") {
		return "", false
	}
	return valueType, true
}

func (e Element) policyValueType(attribute string, value any, applyDefaults, auto bool) (string, bool) {
	if e.Type == "fixed" {
		return ValueTypeFixed, true
	}
	expected := e.EffectiveValue(applyDefaults)
	if expected != nil && attributeValueEquals(attribute, expected, value, auto) {
		return ValueTypeDefault, true
	}
	return "", false
}

// attributes renders a path relative to the cluster in the policy language,
// once with indices and once with "*" in their place. Dotted map keys stay one key,
// e.g. spark_conf["a.b"] becomes spark_conf.a.b. Map keys are not wildcarded: a rule
// such as spark_conf.* constrains values but is not treated as supplying them.
func attributes(path *structpath.PathNode) (indexed, wildcard string) {
	var indexedParts, wildcardParts []string
	for _, node := range path.AsSlice() {
		if key, ok := node.StringKey(); ok {
			indexedParts = append(indexedParts, key)
			wildcardParts = append(wildcardParts, key)
		} else if index, ok := node.Index(); ok {
			indexedParts = append(indexedParts, strconv.Itoa(index))
			wildcardParts = append(wildcardParts, "*")
		}
	}
	return strings.Join(indexedParts, "."), strings.Join(wildcardParts, ".")
}
