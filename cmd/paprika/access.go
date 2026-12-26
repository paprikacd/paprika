/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

// `paprika access check` ends with one of these, so a script can tell a no from
// a failure, which ends with 1 as everywhere else.
const (
	exitAccessRefused = 2
	exitAccessNoRoles = 3
)

// The modes GetMyAccess answers with. Any other means that roles aren't in use.
const (
	accessModeOff     = "off"
	accessModeReport  = "report"
	accessModeEnforce = "enforce"
)

const maxAccessFieldBytes = 512

func newAccessCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "access",
		Short: "See your roles and what they let you do",
	}
	cmd.AddCommand(
		listAccessCmd(ctx, clientFn, output),
		checkAccessCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

func listAccessCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List your roles and where they count",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			access, err := getMyAccess(ctx, clientFn, &paprikav1.GetMyAccessRequest{})
			if err != nil {
				return err
			}
			if *output != outputTable {
				return writeProtoOutput(cmd.OutOrStdout(), *output, access)
			}
			return writeMyRoles(cmd.OutOrStdout(), access)
		},
	}
}

func checkAccessCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "check APP [PERMISSION]",
		Short: "Check what your roles let you do on an application",
		Long: `Check what your roles let you do on an application.

Without PERMISSION it lists every permission. With one, such as releases.rollback,
it says yes or no and why, and ends with 0 when your roles allow it, 2 when they
don't, 3 when this Paprika doesn't use roles and 1 when it couldn't check.`,
		Example: `  paprika access check web -n production
  paprika access check web releases.rollback -n production`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			access, err := getMyAccess(ctx, clientFn, &paprikav1.GetMyAccessRequest{Namespace: nsFn(), Application: args[0]})
			if err != nil {
				return err
			}
			if len(args) == 1 {
				if *output != outputTable {
					return writeProtoOutput(cmd.OutOrStdout(), *output, access)
				}
				return writeApplicationAccess(cmd.OutOrStdout(), access)
			}
			return checkPermission(cmd.OutOrStdout(), *output, access, args[1])
		},
	}
}

func getMyAccess(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	req *paprikav1.GetMyAccessRequest,
) (*paprikav1.GetMyAccessResponse, error) {
	client, err := clientFn()
	if err != nil {
		return nil, fmt.Errorf("create client: %w", err)
	}
	res, err := client.GetMyAccess(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, fmt.Errorf("get access: %w", friendlyError(err))
	}
	return res.Msg, nil
}

func usesRoles(access *paprikav1.GetMyAccessResponse) bool {
	return access.Mode == accessModeReport || access.Mode == accessModeEnforce
}

// modeNote says how far roles count, or nothing when they simply decide.
func modeNote(mode string) string {
	switch mode {
	case accessModeEnforce:
		return ""
	case accessModeReport:
		return "Roles don't decide yet. This is what they would allow."
	case accessModeOff:
		return "This Paprika asks nobody to sign in, so everyone can do everything."
	default:
		return "This Paprika doesn't use roles. Its older access rules decide."
	}
}

func writeMyRoles(w io.Writer, access *paprikav1.GetMyAccessResponse) error {
	if err := writeAccessLines(w, signedInAs(access), modeNote(access.Mode)); err != nil {
		return err
	}
	if !usesRoles(access) {
		return nil
	}
	if len(access.Grants) == 0 {
		return writeAccessLines(w, "You have no role yet. Ask whoever runs this Paprika.")
	}
	rows := make([][]string, 0, len(access.Grants))
	limited := false
	for _, grant := range access.Grants {
		role := grant.Role
		if grant.Limited {
			role, limited = role+"*", true
		}
		rows = append(rows, []string{role, orAll(grant.Namespaces), orAll(grant.Projects), orAll(grant.Applications)})
	}
	if err := writeAccessTable(w, []string{"ROLE", "NAMESPACES", "PROJECTS", "APPLICATIONS"}, rows); err != nil {
		return err
	}
	if limited {
		return writeAccessLines(w, "* An install rule allows less than this role does.")
	}
	return nil
}

func writeApplicationAccess(w io.Writer, access *paprikav1.GetMyAccessResponse) error {
	if err := writeAccessLines(w, modeNote(access.Mode)); err != nil {
		return err
	}
	if !usesRoles(access) {
		return nil
	}
	if err := writeAccessLines(w, "Your roles here: "+orNone(access.Roles)); err != nil {
		return err
	}
	rows := make([][]string, 0, len(access.Permissions))
	for _, permission := range access.Permissions {
		rows = append(rows, []string{permission.Permission, yesNo(permission.Allowed), permission.Role, permission.Label})
	}
	if err := writeAccessTable(w, []string{"PERMISSION", "ALLOWED", "NEEDS", "WHAT IT IS"}, rows); err != nil {
		return err
	}
	if len(access.Owners) == 0 {
		return nil
	}
	return writeAccessLines(w, "Who can give a role here: "+strings.Join(access.Owners, ", "))
}

func checkPermission(w io.Writer, output string, access *paprikav1.GetMyAccessResponse, name string) error {
	if !usesRoles(access) {
		if err := writeUnlessTable(w, output, access); err != nil {
			return err
		}
		return exitCodeError{code: exitAccessNoRoles}
	}
	permission := findPermission(access.Permissions, name)
	if permission == nil {
		return unknownPermission(access.Permissions, name)
	}
	if output != outputTable {
		if err := writeProtoOutput(w, output, permission); err != nil {
			return err
		}
	} else if err := writeAccessLines(w, verdict(permission), modeNote(access.Mode)); err != nil {
		return err
	}
	if !permission.Allowed {
		return exitCodeError{code: exitAccessRefused}
	}
	return nil
}

func writeUnlessTable(w io.Writer, output string, access *paprikav1.GetMyAccessResponse) error {
	if output != outputTable {
		return writeProtoOutput(w, output, access)
	}
	return writeAccessLines(w, modeNote(access.Mode))
}

func verdict(permission *paprikav1.AccessPermission) string {
	if permission.Allowed || permission.Reason == "" {
		return yesNo(permission.Allowed)
	}
	return yesNo(false) + ": " + permission.Reason
}

func findPermission(permissions []*paprikav1.AccessPermission, name string) *paprikav1.AccessPermission {
	for _, permission := range permissions {
		if strings.EqualFold(permission.Permission, name) {
			return permission
		}
	}
	return nil
}

func unknownPermission(permissions []*paprikav1.AccessPermission, name string) error {
	names := make([]string, 0, len(permissions))
	for _, permission := range permissions {
		names = append(names, permission.Permission)
	}
	if len(names) == 0 {
		return errors.New("the server named no permissions")
	}
	return fmt.Errorf("no permission %q; choose one of %s", name, strings.Join(names, ", "))
}

func signedInAs(access *paprikav1.GetMyAccessResponse) string {
	who := access.Email
	if who == "" {
		who = access.Subject
	}
	if who == "" {
		return ""
	}
	if access.Agent != "" {
		signedIn := fmt.Sprintf("Signed in as %s, through the agent %s", who, access.Agent)
		if access.AgentRole == "" {
			return signedIn
		}
		return signedIn + ". Agents stop at " + access.AgentRole + "."
	}
	return "Signed in as " + who
}

func writeAccessLines(w io.Writer, lines ...string) error {
	for _, line := range lines {
		if line == "" {
			continue
		}
		if _, err := fmt.Fprintln(w, sanitizeTerminalDisplay(line, maxAccessFieldBytes)); err != nil {
			return fmt.Errorf("write access: %w", err)
		}
	}
	return nil
}

func writeAccessTable(w io.Writer, header []string, rows [][]string) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, strings.Join(header, "\t")); err != nil {
		return fmt.Errorf("write header: %w", err)
	}
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = sanitizeTerminalDisplay(cell, maxAccessFieldBytes)
		}
		if _, err := fmt.Fprintln(tw, strings.Join(cells, "\t")); err != nil {
			return fmt.Errorf("write row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush table: %w", err)
	}
	return nil
}

func orAll(values []string) string {
	if len(values) == 0 {
		return "all"
	}
	return strings.Join(values, ", ")
}

func orNone(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}
