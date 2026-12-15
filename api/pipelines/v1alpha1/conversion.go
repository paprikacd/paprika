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
package v1alpha1

import (
	"encoding/json"
	"errors"
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/conversion"

	"github.com/benebsworth/paprika/api/pipelines/v1beta1"
)

var (
	_ conversion.Convertible = (*AnalysisRun)(nil)
	_ conversion.Convertible = (*AnalysisTemplate)(nil)
	_ conversion.Convertible = (*Application)(nil)
	_ conversion.Convertible = (*ApplicationSet)(nil)
	_ conversion.Convertible = (*Artifact)(nil)
	_ conversion.Convertible = (*ConftestPolicy)(nil)
	_ conversion.Convertible = (*NotificationConfig)(nil)
	_ conversion.Convertible = (*Pipeline)(nil)
	_ conversion.Convertible = (*Release)(nil)
	_ conversion.Convertible = (*Stage)(nil)
	_ conversion.Convertible = (*Template)(nil)
)

func convertViaJSON[S any, D any](src *S, dst *D, setTypeMeta func(*D)) error {
	if src == nil || dst == nil {
		return errors.New("conversion source and destination must be non-nil")
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return fmt.Errorf("marshal %T for conversion: %w", src, err)
	}
	var out D
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("unmarshal %T for conversion: %w", dst, err)
	}
	if setTypeMeta != nil {
		setTypeMeta(&out)
	}
	*dst = out
	return nil
}

// ConvertTo converts this v1alpha1 AnalysisRun to the hub v1beta1 AnalysisRun.
func (in *AnalysisRun) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.AnalysisRun)
	if !ok {
		return fmt.Errorf("expected *v1beta1.AnalysisRun hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.AnalysisRun) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 AnalysisRun into this v1alpha1 AnalysisRun.
func (in *AnalysisRun) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.AnalysisRun)
	if !ok {
		return fmt.Errorf("expected *v1beta1.AnalysisRun hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *AnalysisRun) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}

// ConvertTo converts this v1alpha1 AnalysisTemplate to the hub v1beta1 AnalysisTemplate.
func (in *AnalysisTemplate) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.AnalysisTemplate)
	if !ok {
		return fmt.Errorf("expected *v1beta1.AnalysisTemplate hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.AnalysisTemplate) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 AnalysisTemplate into this v1alpha1 AnalysisTemplate.
func (in *AnalysisTemplate) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.AnalysisTemplate)
	if !ok {
		return fmt.Errorf("expected *v1beta1.AnalysisTemplate hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *AnalysisTemplate) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}

// ConvertTo converts this v1alpha1 Application to the hub v1beta1 Application.
func (in *Application) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.Application)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Application hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.Application) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 Application into this v1alpha1 Application.
func (in *Application) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.Application)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Application hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *Application) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}

// ConvertTo converts this v1alpha1 ApplicationSet to the hub v1beta1 ApplicationSet.
func (in *ApplicationSet) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.ApplicationSet)
	if !ok {
		return fmt.Errorf("expected *v1beta1.ApplicationSet hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.ApplicationSet) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 ApplicationSet into this v1alpha1 ApplicationSet.
func (in *ApplicationSet) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.ApplicationSet)
	if !ok {
		return fmt.Errorf("expected *v1beta1.ApplicationSet hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *ApplicationSet) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}

// ConvertTo converts this v1alpha1 Artifact to the hub v1beta1 Artifact.
func (in *Artifact) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.Artifact)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Artifact hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.Artifact) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 Artifact into this v1alpha1 Artifact.
func (in *Artifact) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.Artifact)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Artifact hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *Artifact) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}

// ConvertTo converts this v1alpha1 ConftestPolicy to the hub v1beta1 ConftestPolicy.
func (in *ConftestPolicy) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.ConftestPolicy)
	if !ok {
		return fmt.Errorf("expected *v1beta1.ConftestPolicy hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.ConftestPolicy) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 ConftestPolicy into this v1alpha1 ConftestPolicy.
func (in *ConftestPolicy) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.ConftestPolicy)
	if !ok {
		return fmt.Errorf("expected *v1beta1.ConftestPolicy hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *ConftestPolicy) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}

// ConvertTo converts this v1alpha1 NotificationConfig to the hub v1beta1 NotificationConfig.
func (in *NotificationConfig) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.NotificationConfig)
	if !ok {
		return fmt.Errorf("expected *v1beta1.NotificationConfig hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.NotificationConfig) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 NotificationConfig into this v1alpha1 NotificationConfig.
func (in *NotificationConfig) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.NotificationConfig)
	if !ok {
		return fmt.Errorf("expected *v1beta1.NotificationConfig hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *NotificationConfig) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}

// ConvertTo converts this v1alpha1 Pipeline to the hub v1beta1 Pipeline.
func (in *Pipeline) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.Pipeline)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Pipeline hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.Pipeline) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 Pipeline into this v1alpha1 Pipeline.
func (in *Pipeline) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.Pipeline)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Pipeline hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *Pipeline) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}

// ConvertTo converts this v1alpha1 Release to the hub v1beta1 Release.
func (in *Release) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.Release)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Release hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.Release) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 Release into this v1alpha1 Release.
func (in *Release) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.Release)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Release hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *Release) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}

// ConvertTo converts this v1alpha1 Stage to the hub v1beta1 Stage.
func (in *Stage) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.Stage)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Stage hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.Stage) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 Stage into this v1alpha1 Stage.
func (in *Stage) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.Stage)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Stage hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *Stage) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}

// ConvertTo converts this v1alpha1 Template to the hub v1beta1 Template.
func (in *Template) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.Template)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Template hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.Template) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 Template into this v1alpha1 Template.
func (in *Template) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.Template)
	if !ok {
		return fmt.Errorf("expected *v1beta1.Template hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *Template) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}
