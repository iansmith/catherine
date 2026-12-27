package codegen

import "testing"

func TestNewCallbackFuncDecl(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		idlName         string
		params          []callbackParam
		returnType      string
		raisesException bool
		wantSource      string
		wantName        string
		wantErrors      int
	}{
		{
			name:            "void no exception",
			idlName:         "F",
			params:          nil,
			returnType:      "",
			raisesException: false,
			wantSource:      "type F interface {\n\tCall()\n}\n",
			wantName:        "F",
			wantErrors:      0,
		},
		{
			name:            "void with exception",
			idlName:         "F",
			params:          nil,
			returnType:      "",
			raisesException: true,
			wantSource:      "type F interface {\n\tCall() error\n}\n",
			wantName:        "F",
			wantErrors:      0,
		},
		{
			name:            "return type no exception",
			idlName:         "F",
			params:          []callbackParam{{ifaceParam: ifaceParam{goName: "A", goType: "int32"}}},
			returnType:      "string",
			raisesException: false,
			wantSource:      "type F interface {\n\tCall(A int32) string\n}\n",
			wantName:        "F",
			wantErrors:      0,
		},
		{
			name:            "return type with exception",
			idlName:         "F",
			params:          []callbackParam{{ifaceParam: ifaceParam{goName: "A", goType: "int32"}}},
			returnType:      "string",
			raisesException: true,
			wantSource:      "type F interface {\n\tCall(A int32) (string, error)\n}\n",
			wantName:        "F",
			wantErrors:      0,
		},
		{
			name:    "multiple params",
			idlName: "F",
			params: []callbackParam{
				{ifaceParam: ifaceParam{goName: "A", goType: "string"}},
				{ifaceParam: ifaceParam{goName: "B", goType: "bool"}},
			},
			returnType:      "",
			raisesException: false,
			wantSource:      "type F interface {\n\tCall(A string, B bool)\n}\n",
			wantName:        "F",
			wantErrors:      0,
		},
		{
			name:            "variadic param",
			idlName:         "F",
			params:          []callbackParam{{ifaceParam: ifaceParam{goName: "Rest", goType: "string", variadic: true}}},
			returnType:      "",
			raisesException: false,
			wantSource:      "type F interface {\n\tCall(Rest ...string)\n}\n",
			wantName:        "F",
			wantErrors:      0,
		},
		{
			name:            "empty name",
			idlName:         "",
			params:          nil,
			returnType:      "",
			raisesException: false,
			wantSource:      "type X interface {\n\tCall()\n}\n",
			wantName:        "X",
			wantErrors:      1,
		},
		{
			name:            "name needing sanitize",
			idlName:         "my-callback",
			params:          nil,
			returnType:      "",
			raisesException: false,
			wantSource:      "type MyCallback interface {\n\tCall()\n}\n",
			wantName:        "MyCallback",
			wantErrors:      0,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			diag := NewDiagnostics()
			d := NewCallbackFuncDecl(tc.idlName, tc.params, tc.returnType, tc.raisesException, diag)
			if d == nil {
				t.Fatal("NewCallbackFuncDecl returned nil")
			}
			if got := d.declName(); got != tc.wantName {
				t.Errorf("declName() = %q, want %q", got, tc.wantName)
			}
			if got := d.declSource(); got != tc.wantSource {
				t.Errorf("declSource() = %q, want %q", got, tc.wantSource)
			}
			if got := len(diag.Errors()); got != tc.wantErrors {
				t.Errorf("error count = %d, want %d (diag: %s)", got, tc.wantErrors, diag.Format())
			}
		})
	}
}
