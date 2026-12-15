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

	"github.com/benebsworth/paprika/api/observability/v1beta1"
)

var (
	_ conversion.Convertible = (*ObservabilityProvider)(nil)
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

// ConvertTo converts this v1alpha1 ObservabilityProvider to the hub v1beta1 ObservabilityProvider.
func (in *ObservabilityProvider) ConvertTo(dstRaw conversion.Hub) error {
	dst, ok := dstRaw.(*v1beta1.ObservabilityProvider)
	if !ok {
		return fmt.Errorf("expected *v1beta1.ObservabilityProvider hub, got %T", dstRaw)
	}
	return convertViaJSON(in, dst, func(out *v1beta1.ObservabilityProvider) {
		if out.APIVersion != "" {
			out.APIVersion = v1beta1.SchemeGroupVersion.String()
		}
	})
}

// ConvertFrom converts from the hub v1beta1 ObservabilityProvider into this v1alpha1 ObservabilityProvider.
func (in *ObservabilityProvider) ConvertFrom(srcRaw conversion.Hub) error {
	src, ok := srcRaw.(*v1beta1.ObservabilityProvider)
	if !ok {
		return fmt.Errorf("expected *v1beta1.ObservabilityProvider hub, got %T", srcRaw)
	}
	return convertViaJSON(src, in, func(out *ObservabilityProvider) {
		if out.APIVersion != "" {
			out.APIVersion = SchemeGroupVersion.String()
		}
	})
}
