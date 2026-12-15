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
package v1beta1

import "sigs.k8s.io/controller-runtime/pkg/conversion"

var (
	_ conversion.Hub = (*AnalysisRun)(nil)
	_ conversion.Hub = (*AnalysisTemplate)(nil)
	_ conversion.Hub = (*Application)(nil)
	_ conversion.Hub = (*ApplicationSet)(nil)
	_ conversion.Hub = (*Artifact)(nil)
	_ conversion.Hub = (*ConftestPolicy)(nil)
	_ conversion.Hub = (*NotificationConfig)(nil)
	_ conversion.Hub = (*Pipeline)(nil)
	_ conversion.Hub = (*Release)(nil)
	_ conversion.Hub = (*Stage)(nil)
	_ conversion.Hub = (*Template)(nil)
)

// Hub marks AnalysisRun as the conversion hub (storage version) for this resource.
func (*AnalysisRun) Hub() {}

// Hub marks AnalysisTemplate as the conversion hub (storage version) for this resource.
func (*AnalysisTemplate) Hub() {}

// Hub marks Application as the conversion hub (storage version) for this resource.
func (*Application) Hub() {}

// Hub marks ApplicationSet as the conversion hub (storage version) for this resource.
func (*ApplicationSet) Hub() {}

// Hub marks Artifact as the conversion hub (storage version) for this resource.
func (*Artifact) Hub() {}

// Hub marks ConftestPolicy as the conversion hub (storage version) for this resource.
func (*ConftestPolicy) Hub() {}

// Hub marks NotificationConfig as the conversion hub (storage version) for this resource.
func (*NotificationConfig) Hub() {}

// Hub marks Pipeline as the conversion hub (storage version) for this resource.
func (*Pipeline) Hub() {}

// Hub marks Release as the conversion hub (storage version) for this resource.
func (*Release) Hub() {}

// Hub marks Stage as the conversion hub (storage version) for this resource.
func (*Stage) Hub() {}

// Hub marks Template as the conversion hub (storage version) for this resource.
func (*Template) Hub() {}
