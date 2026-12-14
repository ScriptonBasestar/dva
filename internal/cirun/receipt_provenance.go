package cirun

// ReceiptProvenance records resolved limits and invocation context. Trigger
// scheduled is caller-provided information, not proof of a scheduler.
type ReceiptProvenance struct {
	Version              int    `json:"version"`
	ConfigPath           string `json:"config_path,omitempty"`
	ProfileSHA256        string `json:"profile_sha256"`
	Trigger              string `json:"trigger"`
	ExecutionTimeout     string `json:"execution_timeout,omitempty"`
	AdmissionWaitTimeout string `json:"admission_wait_timeout,omitempty"`
}

func receiptProvenance(opts Options) (*ReceiptProvenance, error) {
	digest, err := resolvedProfileDigest(opts)
	if err != nil {
		return nil, err
	}
	trigger := "direct"
	if environmentValue(opts.Env, "DVA_CI_TRIGGER") == "scheduled" {
		trigger = "scheduled"
	}
	if opts.QueueShare {
		trigger = "queue_wait"
	}
	if opts.Request != nil {
		trigger = "queue_drain"
	}
	p := &ReceiptProvenance{
		Version: 1, ConfigPath: opts.ConfigPath, ProfileSHA256: digest,
		Trigger: trigger, ExecutionTimeout: opts.Profile.Timeout,
	}
	if opts.Profile.Admission != nil {
		p.AdmissionWaitTimeout = opts.Profile.Admission.WaitTimeout
	}
	return p, nil
}
