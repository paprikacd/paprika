package auth

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// satelliteLink is served to enrolled clusters on a route of its own, which
// authenticates the cluster. No person or agent reaches it.
const satelliteLink = "paprika.v1.SatelliteLink"

// servedProcedures lists every method of the services behind the interceptor,
// from the generated descriptors.
func servedProcedures(t *testing.T) []string {
	t.Helper()
	var procedures []string
	for _, pkg := range []protoreflect.FullName{"paprika.v1", "paprika.stream.v1", "paprika.workflows.v1", "paprika.intelligence.v1"} {
		before := len(procedures)
		protoregistry.GlobalFiles.RangeFilesByPackage(pkg, func(fd protoreflect.FileDescriptor) bool {
			for si := range fd.Services().Len() {
				svc := fd.Services().Get(si)
				if svc.FullName() == satelliteLink {
					continue
				}
				for mi := range svc.Methods().Len() {
					procedures = append(procedures, "/"+string(svc.FullName())+"/"+string(svc.Methods().Get(mi).Name()))
				}
			}
			return true
		})
		require.Greater(t, len(procedures), before, "package %s must be linked in", pkg)
	}
	return procedures
}

// A new API method fails here until permissions.go says what it needs.
func TestEveryProcedureDeclaresAPermission(t *testing.T) {
	t.Parallel()
	served := map[string]bool{}
	for _, procedure := range servedProcedures(t) {
		served[procedure] = true
		p, ok := PermissionFor(procedure)
		if !ok {
			t.Errorf("%s has no permission: add it to procedurePermissions in permissions.go", procedure)
			continue
		}
		require.NotEmpty(t, p.Permission, procedure)
		require.Equal(t, p.Action == ActionRead || procedureReadsAsWrite[procedure], p.Permission.ReadOnly(),
			"%s is a %s but needs %s", procedure, p.Action, p.Permission)
	}
	for procedure := range procedurePermissions {
		require.True(t, served[procedure], "%s is declared but no service has it", procedure)
	}
}

// procedureReadsAsWrite lists the methods that change nothing and still ask
// auth.rbac rules for write. They were classified by name before permissions
// existed, and an install's rules must keep giving the same answer.
var procedureReadsAsWrite = map[string]bool{
	"/paprika.v1.PaprikaService/QueryApplications":             true,
	"/paprika.v1.PaprikaService/QueryApplicationSignals":       true,
	"/paprika.v1.PaprikaService/QueryCost":                     true,
	"/paprika.v1.PaprikaService/QueryFleetMap":                 true,
	"/paprika.v1.PaprikaService/QueryFleetMatrix":              true,
	"/paprika.v1.PaprikaService/Render":                        true,
	"/paprika.v1.PaprikaService/ResolveSource":                 true,
	"/paprika.v1.PaprikaService/ValidateObservabilityProvider": true,
}

// The recorded file holds what auth.rbac rules were matched against before
// permissions existed. Changing a line changes who can do what on installs
// that already have rules, so add lines for new methods and leave the others.
func TestExistingRulesKeepTheirMeaning(t *testing.T) {
	t.Parallel()
	file, err := os.Open("testdata/procedure_actions.tsv")
	require.NoError(t, err)
	defer file.Close()
	lines := bufio.NewScanner(file)
	count := 0
	for lines.Scan() {
		fields := strings.Split(lines.Text(), "\t")
		require.Len(t, fields, 3)
		action, resource := ActionFor(fields[0])
		require.Equal(t, fields[1], string(action), fields[0])
		require.Equal(t, fields[2], string(resource), fields[0])
		count++
	}
	require.NoError(t, lines.Err())
	require.Equal(t, len(servedProcedures(t)), count, "add a line for each new method")
}
