package v1alpha1

import (
	"time"

	"k8s.io/apimachinery/pkg/util/validation/field"

	api "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func validateApplicationSelfHeal(app *api.Application) field.ErrorList {
	if app.Spec.SelfHeal == nil {
		return nil
	}
	var errs field.ErrorList
	path := field.NewPath("spec", "selfHeal")
	threshold := app.Spec.SelfHeal.HealthFailureThreshold
	// Zero is the typed representation of an omitted field, whose default is 1.
	// The CRD schema rejects an explicitly supplied zero.
	if threshold < 0 || threshold > api.MaxHealthFailureThreshold {
		errs = append(errs, field.Invalid(path.Child("healthFailureThreshold"), threshold, "must be between 1 and 10"))
	}
	if window := app.Spec.SelfHeal.HealthRevertWindow; window != "" {
		if d, err := time.ParseDuration(window); err != nil || d < 0 {
			errs = append(errs, field.Invalid(path.Child("healthRevertWindow"), window, `must be a duration such as "10m", or "0s" for no limit`))
		}
	}
	return errs
}
