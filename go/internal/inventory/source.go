package inventory

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type sourceFunction struct {
	packageName string
	receiver    string
	method      string
	path        string
	declaration *ast.FuncDecl
	fileSet     *token.FileSet
}

type operationEvidence struct {
	area       string
	httpMethod string
	path       string
	operation  string
	source     string
}

// Scan returns the exported, typed API methods in an OCI SDK source tree.
// It uses generated request.HTTPRequest and CallWithServiceAndOperationName
// literals when present and does not infer HTTP behavior from method names.
func Scan(sdkRoot string) ([]Operation, error) {
	root, err := filepath.Abs(sdkRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve SDK source root: %w", err)
	}
	if info, err := os.Stat(root); err != nil {
		return nil, fmt.Errorf("open SDK source root %q: %w", root, err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("SDK source root %q is not a directory", root)
	}

	paths := make([]string, 0, 256)
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == root {
				return nil
			}
			name := entry.Name()
			if name == ".git" || name == "example" || name == "cmd" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), ".go") && !strings.HasSuffix(entry.Name(), "_test.go") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk SDK source tree: %w", err)
	}
	sort.Strings(paths)

	methods := make(map[string]*sourceFunction)
	helpers := make(map[string]*sourceFunction)
	for _, path := range paths {
		fileSet := token.NewFileSet()
		file, err := parser.ParseFile(fileSet, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("parse SDK source %q: %w", relativePath(root, path), err)
		}
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Recv == nil || len(function.Recv.List) == 0 || function.Name == nil {
				continue
			}
			receiver := receiverName(function.Recv.List[0].Type)
			if file.Name.Name == "common" || !strings.HasSuffix(receiver, "Client") {
				continue
			}
			item := &sourceFunction{
				packageName: file.Name.Name,
				receiver:    receiver,
				method:      function.Name.Name,
				path:        path,
				declaration: function,
				fileSet:     fileSet,
			}
			key := functionKey(item.packageName, receiver, function.Name.Name)
			if function.Name.IsExported() && acceptsTypedRequest(function.Type) {
				if _, exists := methods[key]; exists {
					return nil, fmt.Errorf("duplicate exported SDK operation %s", operationID(item.packageName, receiver, function.Name.Name))
				}
				methods[key] = item
			} else if !function.Name.IsExported() {
				helpers[key] = item
			}
		}
	}

	operations := make([]Operation, 0, len(methods))
	for _, method := range methods {
		operation := Operation{
			ID:      operationID(method.packageName, method.receiver, method.method),
			Package: method.packageName,
			Client:  method.receiver,
			Method:  method.method,
			Area:    "unknown",
			Class:   ClassUnknown,
		}
		helper := helpers[functionKey(method.packageName, method.receiver, lowerFirst(method.method))]
		if helper != nil {
			evidence := readEvidence(helper, root)
			operation.Area = evidence.area
			if operation.Area == "" {
				operation.Area = "unknown"
			}
			operation.HTTPMethod = evidence.httpMethod
			operation.Path = evidence.path
			operation.Evidence = evidence.source
		} else {
			line := method.fileSet.Position(method.declaration.Pos()).Line
			operation.Evidence = fmt.Sprintf("%s:%d: SDK client method accepts a typed request; no generated operation helper was found", relativePath(root, method.path), line)
		}
		if operation.Evidence == "" {
			line := helper.fileSet.Position(helper.declaration.Pos()).Line
			operation.Evidence = fmt.Sprintf("%s:%d: SDK operation helper found, but HTTP and OCI service metadata were not available as literals", relativePath(root, helper.path), line)
		}
		operations = append(operations, operation)
	}
	sortOperations(operations)
	if err := AssignFunctionalAreas(operations); err != nil {
		return nil, err
	}
	if err := ClassifyOperations(operations); err != nil {
		return nil, err
	}
	return operations, nil
}

func readEvidence(function *sourceFunction, root string) operationEvidence {
	evidence := operationEvidence{}
	if function.declaration.Body == nil {
		return evidence
	}
	ast.Inspect(function.declaration.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch selector.Sel.Name {
		case "HTTPRequest":
			if len(call.Args) > 0 && evidence.httpMethod == "" {
				evidence.httpMethod = httpMethodLiteral(call.Args[0])
			}
			if len(call.Args) > 1 && evidence.path == "" {
				evidence.path, _ = stringLiteral(call.Args[1])
			}
		case "CallWithServiceAndOperationName":
			if len(call.Args) > 2 && evidence.area == "" {
				evidence.area, _ = stringLiteral(call.Args[2])
			}
			if len(call.Args) > 3 && evidence.operation == "" {
				evidence.operation, _ = stringLiteral(call.Args[3])
			}
		case "CallWithDetails":
			if len(call.Args) > 2 {
				if service, operation := clientCallDetails(call.Args[2]); evidence.area == "" {
					evidence.area = service
					if evidence.operation == "" {
						evidence.operation = operation
					}
				}
			}
		}
		return true
	})

	line := function.fileSet.Position(function.declaration.Pos()).Line
	parts := []string{fmt.Sprintf("%s:%d", relativePath(root, function.path), line)}
	if evidence.httpMethod != "" {
		parts = append(parts, "HTTP "+evidence.httpMethod)
	} else {
		parts = append(parts, "HTTP method unknown")
	}
	if evidence.path != "" {
		parts = append(parts, "path "+evidence.path)
	}
	if evidence.area != "" {
		parts = append(parts, "service "+evidence.area)
	}
	if evidence.operation != "" {
		parts = append(parts, "operation "+evidence.operation)
	}
	evidence.source = strings.Join(parts, "; ")
	return evidence
}

func acceptsTypedRequest(function *ast.FuncType) bool {
	if function == nil || function.Params == nil {
		return false
	}
	for _, field := range function.Params.List {
		if strings.HasSuffix(typeIdentifier(field.Type), "Request") {
			return true
		}
	}
	return false
}

func typeIdentifier(expression ast.Expr) string {
	switch value := expression.(type) {
	case *ast.Ident:
		return value.Name
	case *ast.StarExpr:
		return typeIdentifier(value.X)
	case *ast.SelectorExpr:
		return value.Sel.Name
	case *ast.IndexExpr:
		return typeIdentifier(value.X)
	case *ast.IndexListExpr:
		return typeIdentifier(value.X)
	case *ast.ParenExpr:
		return typeIdentifier(value.X)
	default:
		return ""
	}
}

func receiverName(expression ast.Expr) string {
	for {
		switch value := expression.(type) {
		case *ast.StarExpr:
			expression = value.X
		case *ast.ParenExpr:
			expression = value.X
		case *ast.IndexExpr:
			expression = value.X
		case *ast.IndexListExpr:
			expression = value.X
		case *ast.Ident:
			return value.Name
		default:
			return ""
		}
	}
}

func httpMethodLiteral(expression ast.Expr) string {
	switch value := expression.(type) {
	case *ast.SelectorExpr:
		if strings.HasPrefix(value.Sel.Name, "Method") {
			return strings.ToUpper(strings.TrimPrefix(value.Sel.Name, "Method"))
		}
	case *ast.BasicLit:
		if value.Kind == token.STRING {
			method, err := strconv.Unquote(value.Value)
			if err == nil {
				return strings.ToUpper(method)
			}
		}
	}
	return ""
}

func stringLiteral(expression ast.Expr) (string, bool) {
	literal, ok := expression.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(literal.Value)
	return value, err == nil
}

func clientCallDetails(expression ast.Expr) (service, operation string) {
	if pointer, ok := expression.(*ast.UnaryExpr); ok {
		expression = pointer.X
	}
	literal, ok := expression.(*ast.CompositeLit)
	if !ok {
		return "", ""
	}
	for _, element := range literal.Elts {
		field, ok := element.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		name, ok := field.Key.(*ast.Ident)
		if !ok {
			continue
		}
		value, ok := stringLiteral(field.Value)
		if !ok {
			continue
		}
		switch name.Name {
		case "ServiceName":
			service = value
		case "OperationName":
			operation = value
		}
	}
	return service, operation
}

func classForHTTPMethod(method string) string {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead:
		return ClassRead
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return ClassWrite
	default:
		return ClassUnknown
	}
}

func operationID(packageName, receiver, method string) string {
	return packageName + "." + receiver + "." + method
}

func functionKey(packageName, receiver, method string) string {
	return packageName + "." + receiver + "." + method
}

func lowerFirst(value string) string {
	if value == "" {
		return value
	}
	return strings.ToLower(value[:1]) + value[1:]
}

func relativePath(root, path string) string {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(relative)
}
