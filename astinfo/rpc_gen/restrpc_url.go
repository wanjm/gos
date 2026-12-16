package rpcgen

import (
	"fmt"
	"go/ast"
	"regexp"
	"strconv"
	"strings"

	"github.com/wanjm/gos/astbasic"
	"github.com/wanjm/gos/astinfo"
)

// genURLFunc is copied into every restrpc client file.
// It replaces {name} from the path map, then appends the query.
const genURLFunc = `
// genUrl substitutes {name} in rawURL from path, then appends query.
// A path value is escaped before replace. An empty path value or a {name} left in the URL returns an error.
func genUrl(rawURL string, path map[string]string, query url.Values) (string, error) {
	keys := make([]string, 0, len(path))
	for key := range path {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, key := range keys {
		value := path[key]
		if value == "" {
			return "", fmt.Errorf("%s is empty", key)
		}
		rawURL = strings.ReplaceAll(rawURL, "{"+key+"}", url.PathEscape(value))
	}
	if strings.Contains(rawURL, "{") {
		return "", fmt.Errorf("unreplaced path in %s", rawURL)
	}
	if len(query) == 0 {
		return rawURL, nil
	}
	if strings.Contains(rawURL, "?") {
		return rawURL + "&" + query.Encode(), nil
	}
	return rawURL + "?" + query.Encode(), nil
}
`

var restrpcPathPattern = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// restrpcURLCall describes the generated helper a method uses to build its URL.
// BodyArg is nil for GET and HEAD, and the request value when the body is still sent.
type restrpcURLCall struct {
	FuncName string
	Code     string
	Strconv  bool
	BodyArg  string
}

// buildRestrpcURLCall writes the method-specific URL helper for one request struct.
// Path placeholders are filled from matching JSON names and those fields are left out of the query.
func buildRestrpcURLCall(receiverType, methodName, argName, argType, rawURL string, request *astinfo.Field, query bool) (*restrpcURLCall, error) {
	text, literal, err := restrpcURLLiteral(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", methodName, err)
	}
	names, err := restrpcPathNames(text)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", methodName, err)
	}
	if len(names) == 0 && !query {
		return nil, nil
	}
	if request == nil {
		if len(names) > 0 {
			return nil, fmt.Errorf("%s url %s needs a request struct", methodName, text)
		}
		return nil, nil
	}
	if astinfo.PointerDepth(request.Type) > 1 {
		return nil, fmt.Errorf("%s request must be a struct or a pointer to a struct", methodName)
	}
	st, ok := astinfo.GetBasicType(request.Type).(*astinfo.Struct)
	if !ok {
		return nil, fmt.Errorf("%s request must be a struct or a pointer to a struct", methodName)
	}
	funcName := astbasic.FirstLower(methodName) + "URL"
	code, usesStrconv, err := renderRestrpcURL(receiverType, funcName, argName, argType, literal, st, names, query, astinfo.PointerDepth(request.Type) == 1)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", methodName, err)
	}
	body := "nil"
	if !query {
		body = argName
	}
	return &restrpcURLCall{
		FuncName: funcName,
		Code:     code,
		Strconv:  usesStrconv,
		BodyArg:  body,
	}, nil
}

// renderRestrpcURL writes one URL helper for a request struct.
// It maps {jsonName} onto path and writes the other exported fields into the query when query is set.
func renderRestrpcURL(receiverType, funcName, argName, argType, urlLiteral string, st *astinfo.Struct, names []string, query bool, nilCheck bool) (string, bool, error) {
	want := map[string]bool{}
	for _, name := range names {
		want[name] = true
	}
	var pathLines []string
	var queryStmts []string
	usesStrconv := false
	seen := map[string]bool{}
	for _, field := range st.FlatFields() {
		if field.Name == "" || !ast.IsExported(field.Name) {
			continue
		}
		jsonName, omitempty, skip := jsonMeta(field)
		if skip {
			continue
		}
		expr := argName + "." + field.Name
		if want[jsonName] {
			if !isRaw(field.Type, "string") {
				return "", false, fmt.Errorf("path field %s must be a string", field.Name)
			}
			pathLines = append(pathLines, fmt.Sprintf("\t\t%q: %s,\n", jsonName, expr))
			seen[jsonName] = true
			continue
		}
		if !query {
			continue
		}
		lines, fieldStrconv, err := queryLines(expr, jsonName, field.Type, omitempty)
		if err != nil {
			return "", false, fmt.Errorf("field %s: %w", field.Name, err)
		}
		usesStrconv = usesStrconv || fieldStrconv
		queryStmts = append(queryStmts, lines)
	}
	for _, name := range names {
		if !seen[name] {
			return "", false, fmt.Errorf("url placeholder %s matches no request field", name)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "// %s builds the request URL for this call.\n", funcName)
	b.WriteString("// It fills path variables from the request and appends the remaining query fields.\n")
	fmt.Fprintf(&b, "func (receiver *%s) %s(%s %s) (string, error) {\n", receiverType, funcName, argName, argType)
	if nilCheck {
		fmt.Fprintf(&b, "\tif %s == nil {\n\t\treturn \"\", fmt.Errorf(\"request is nil\")\n\t}\n", argName)
	}
	if len(pathLines) == 0 {
		b.WriteString("\tvar path map[string]string\n")
	} else {
		b.WriteString("\tpath := map[string]string{\n")
		for _, line := range pathLines {
			b.WriteString(line)
		}
		b.WriteString("\t}\n")
	}
	if len(queryStmts) == 0 {
		b.WriteString("\tvar query url.Values\n")
	} else {
		b.WriteString("\tquery := url.Values{}\n")
		for _, line := range queryStmts {
			b.WriteString(line)
		}
	}
	fmt.Fprintf(&b, "\treturn genUrl(%s, path, query)\n}\n", urlLiteral)
	return b.String(), usesStrconv, nil
}

// restrpcURLLiteral returns the URL text and the Go string literal stored on the method.
// The annotation value keeps its quotes so it can be pasted into generated code.
func restrpcURLLiteral(raw string) (string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", fmt.Errorf("url is empty")
	}
	if strings.HasPrefix(raw, `"`) {
		text, err := strconv.Unquote(raw)
		if err != nil {
			return "", "", err
		}
		return text, raw, nil
	}
	return raw, strconv.Quote(raw), nil
}

// restrpcPathNames returns {name} placeholders in left-to-right order.
// A name that appears twice is returned once. A leftover brace is an error.
func restrpcPathNames(urlText string) ([]string, error) {
	matches := restrpcPathPattern.FindAllStringSubmatch(urlText, -1)
	var names []string
	seen := map[string]bool{}
	for _, match := range matches {
		if seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		names = append(names, match[1])
	}
	if strings.Contains(stripPathNames(urlText, names), "{") {
		return nil, fmt.Errorf("malformed url placeholder in %s", urlText)
	}
	return names, nil
}

// stripPathNames removes recognized placeholders so a leftover brace can be reported.
// The caller treats a remaining "{" as a malformed placeholder.
func stripPathNames(urlText string, names []string) string {
	for _, name := range names {
		urlText = strings.ReplaceAll(urlText, "{"+name+"}", "")
	}
	return urlText
}

// jsonMeta reads the JSON name and omitempty flag of one field.
// json:"-" is skipped. A missing tag uses the field name with a lower first letter.
func jsonMeta(field *astinfo.Field) (string, bool, bool) {
	name := field.GetJsonName()
	if name == "" || name == "-" {
		return "", false, true
	}
	omitempty := false
	if field.Tags != nil {
		for _, part := range strings.Split(field.Tags["json"], ",")[1:] {
			if strings.TrimSpace(part) == "omitempty" {
				omitempty = true
			}
		}
	}
	return name, omitempty, false
}

// queryLines writes the url.Values statements for one field.
// omitempty wraps the statement in the zero check for that type.
func queryLines(expr, jsonName string, typ astinfo.Typer, omitempty bool) (string, bool, error) {
	if astinfo.PointerDepth(typ) > 1 {
		return "", false, fmt.Errorf("unsupported type")
	}
	if astinfo.IsPointer(typ) {
		inner, uses, err := querySet(jsonName, "*"+expr, typ.(*astinfo.PointerType).Typer)
		if err != nil {
			return "", false, err
		}
		return "\tif " + expr + " != nil {\n\t\t" + inner + "\n\t}\n", uses, nil
	}
	line, uses, err := querySet(jsonName, expr, typ)
	if err != nil {
		return "", false, err
	}
	if !omitempty {
		return "\t" + line + "\n", uses, nil
	}
	guard, err := omitemptyGuard(expr, typ)
	if err != nil {
		return "", false, err
	}
	return "\tif " + guard + " {\n\t\t" + line + "\n\t}\n", uses, nil
}

// querySet writes one Set or Add call for a field value.
// Slices use Add once per element.
func querySet(jsonName, expr string, typ astinfo.Typer) (string, bool, error) {
	if elem := arrayElem(typ); elem != nil {
		item, uses, err := formatValue("item", elem)
		if err != nil {
			return "", false, err
		}
		return "for _, item := range " + expr + " {\n\t\tquery.Add(" + strconv.Quote(jsonName) + ", " + item + ")\n\t}", uses, nil
	}
	value, uses, err := formatValue(expr, typ)
	if err != nil {
		return "", false, err
	}
	return "query.Set(" + strconv.Quote(jsonName) + ", " + value + ")", uses, nil
}

// formatValue converts a basic value into the string stored in the query.
// The bool result tells the caller to import strconv.
func formatValue(expr string, typ astinfo.Typer) (string, bool, error) {
	raw, ok := astinfo.GetBasicType(typ).(*astinfo.RawType)
	if !ok {
		return "", false, fmt.Errorf("unsupported type %s", typ.RefName(nil))
	}
	switch raw.IDName() {
	case "string":
		return expr, false, nil
	case "bool":
		return "strconv.FormatBool(" + expr + ")", true, nil
	case "int", "int8", "int16", "int32", "int64", "rune":
		return "strconv.FormatInt(int64(" + expr + "), 10)", true, nil
	case "uint", "uint8", "uint16", "uint32", "uint64", "byte":
		return "strconv.FormatUint(uint64(" + expr + "), 10)", true, nil
	case "float32":
		return "strconv.FormatFloat(float64(" + expr + "), 'f', -1, 32)", true, nil
	case "float64":
		return "strconv.FormatFloat(" + expr + ", 'f', -1, 64)", true, nil
	default:
		return "", false, fmt.Errorf("unsupported type %s", raw.IDName())
	}
}

// omitemptyGuard returns the condition that skips an empty query value.
// It follows the json omitempty zero values for strings, bools, numbers, and slices.
func omitemptyGuard(expr string, typ astinfo.Typer) (string, error) {
	if arrayElem(typ) != nil {
		return "len(" + expr + ") > 0", nil
	}
	raw, ok := astinfo.GetBasicType(typ).(*astinfo.RawType)
	if !ok {
		return "", fmt.Errorf("unsupported type %s", typ.RefName(nil))
	}
	switch raw.IDName() {
	case "string":
		return expr + ` != ""`, nil
	case "bool":
		return expr, nil
	case "int", "int8", "int16", "int32", "int64", "rune", "uint", "uint8", "uint16", "uint32", "uint64", "byte", "float32", "float64":
		return expr + " != 0", nil
	default:
		return "", fmt.Errorf("unsupported type %s", raw.IDName())
	}
}

// arrayElem returns the element type of a slice.
// A non-slice returns nil.
func arrayElem(typ astinfo.Typer) astinfo.Typer {
	arr, ok := astinfo.GetBasicType(typ).(*astinfo.ArrayType)
	if !ok {
		return nil
	}
	return arr.Typer
}

// isRaw reports whether typ is the named basic type after unwrapping pointers and aliases.
// Path variables accept only string.
func isRaw(typ astinfo.Typer, name string) bool {
	raw, ok := astinfo.GetBasicType(typ).(*astinfo.RawType)
	return ok && raw.IDName() == name
}
