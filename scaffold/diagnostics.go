package scaffold

import (
	"errors"
	"fmt"

	"github.com/capstan-operator/capstan/internal/diag"
)

type problem struct {
	message string
	help    string
}

func refuse(message string, helps ...string) *diag.Diagnostic {
	return &diag.Diagnostic{Message: message, Helps: helps}
}

func invalid(problems ...problem) error {
	if len(problems) == 1 {
		return refuse(problems[0].message, problems[0].help)
	}
	d := &diag.Diagnostic{Message: "the names are not valid"}
	var causes []error
	for _, p := range problems {
		causes = append(causes, errors.New(p.message))
		d.Helps = append(d.Helps, p.help)
	}
	d.Cause = errors.Join(causes...)

	return d
}

func kindProblem(kind string) problem {
	return problem{
		message: fmt.Sprintf("kind %q must be an exported Go identifier made of letters and digits", kind),
		help:    "name the kind with letters and digits, starting with a capital letter, such as Widget",
	}
}
