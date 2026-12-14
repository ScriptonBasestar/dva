package config

import (
	"encoding/json"
	"fmt"
)

type ciStepAlias CIStep

type ciOCIStepWire struct {
	Name      string   `yaml:"name" json:"name"`
	DependsOn []string `yaml:"depends_on,omitempty" json:"depends_on,omitempty"`
	Timeout   string   `yaml:"timeout" json:"timeout"`
	OCI       *CIOCI   `yaml:"oci" json:"oci"`
	Reuse     *CIReuse `yaml:"reuse,omitempty" json:"reuse,omitempty"`
}

func (s CIStep) MarshalJSON() ([]byte, error) {
	if err := s.validateUnverifiedCodes(); err != nil {
		return nil, err
	}
	if s.OCI != nil && s.Condition != nil {
		return nil, fmt.Errorf("condition is only supported by native run steps")
	}
	if s.OCI != nil && s.ChildCI != "" {
		return nil, fmt.Errorf("child_ci is only supported by native run steps")
	}
	if s.OCI != nil && s.HostSlot {
		return nil, fmt.Errorf("host_slot is only supported by native run steps")
	}
	if s.OCI == nil {
		return json.Marshal(ciStepAlias(s))
	}
	return json.Marshal(ciOCIStepWire{Name: s.Name, DependsOn: s.DependsOn, Timeout: s.Timeout, OCI: s.OCI, Reuse: s.Reuse})
}

func (s CIStep) MarshalYAML() (any, error) {
	if err := s.validateUnverifiedCodes(); err != nil {
		return nil, err
	}
	if s.OCI != nil && s.Condition != nil {
		return nil, fmt.Errorf("condition is only supported by native run steps")
	}
	if s.OCI != nil && s.ChildCI != "" {
		return nil, fmt.Errorf("child_ci is only supported by native run steps")
	}
	if s.OCI != nil && s.HostSlot {
		return nil, fmt.Errorf("host_slot is only supported by native run steps")
	}
	if s.OCI == nil {
		return ciStepAlias(s), nil
	}
	return ciOCIStepWire{Name: s.Name, DependsOn: s.DependsOn, Timeout: s.Timeout, OCI: s.OCI, Reuse: s.Reuse}, nil
}
