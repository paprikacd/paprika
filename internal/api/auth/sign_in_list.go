package auth

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// APIServerSubject is who the API server is when it calls the observability
// gateway for itself.
const APIServerSubject = "paprika-api-server"

// ErrNotOnSignInList means a valid sign-in belongs to someone this install
// doesn't let in.
var ErrNotOnSignInList = fmt.Errorf("not on the sign-in list: %w", ErrUnauthenticated)

// refusedHeader tells the console and the CLI that the body is for the person.
const refusedHeader = "X-Paprika-Refused"

// notOnSignInList tells someone at the end of a sign-in.
const notOnSignInList = "This Paprika lets in only the people on its sign-in list, and this account isn't on it. Ask whoever runs it to add you, or sign in with another account."

// SignInList says who may use an install at all, before any rule or role. A nil
// list lets in everyone the sign-in provider does.
type SignInList struct {
	subjects []string
	// others are let in whatever the list says: accounts that the server's own
	// settings create, not the sign-in provider.
	others []string
}

// NewSignInList returns nil when subjects is empty. Owners are always on the
// list, so that a mistake in it can't keep them out.
func NewSignInList(subjects, owners []string) (*SignInList, error) {
	if len(subjects) == 0 {
		return nil, nil
	}
	list := &SignInList{subjects: slices.Concat(subjects, owners)}
	for _, subject := range list.subjects {
		if err := validateSignInSubject(subject); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// validateSignInSubject refuses an entry that could never match or that would
// match everyone, so that a typing mistake stops the server at the deploy.
func validateSignInSubject(subject string) error {
	kind, name, named := strings.Cut(subject, ":")
	switch {
	case subject == "" || strings.TrimSpace(subject) != subject:
		return fmt.Errorf("auth.allowedSubjects: %q is empty or has spaces around it", subject)
	case strings.Contains(subject, "*"):
		return fmt.Errorf("auth.allowedSubjects: %q: name each person or group; leave the list empty to let everyone in", subject)
	case kind == "user" && !strings.Contains(name, "@"), kind == "group" && name == "":
		return fmt.Errorf("auth.allowedSubjects: %q names nobody; use user:<email> or group:<name>", subject)
	case !named && strings.Contains(subject, "@"):
		return fmt.Errorf("auth.allowedSubjects: write %q as %q", subject, "user:"+subject)
	case kind == "ci":
		return errors.New("auth.allowedSubjects: CI jobs can't sign in")
	}
	return nil
}

// Letting returns a copy of the list that also lets subjects in.
func (l *SignInList) Letting(subjects ...string) *SignInList {
	if l == nil {
		return nil
	}
	return &SignInList{subjects: l.subjects, others: slices.Concat(l.others, subjects)}
}

// Check returns ErrNotOnSignInList unless p may use this install.
func (l *SignInList) Check(p *Principal) error {
	if l == nil || roleSubjectMatches(l.subjects, p) || slices.Contains(l.others, p.Subject) {
		return nil
	}
	return ErrNotOnSignInList
}
