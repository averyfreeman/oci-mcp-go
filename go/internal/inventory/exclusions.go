package inventory

// exclusions is intentionally explicit. Operation names are reviewed against
// the corresponding SDK request and response definitions; the inventory does
// not infer exclusions from broad name patterns.
var exclusions = map[string]string{
	"bds.BdsClient.ExecuteBootstrapScript":                                       "excluded by policy: the SDK request supplies bootstrap script details for remote execution",
	"computeinstanceagent.ComputeInstanceAgentClient.CreateInstanceAgentCommand": "excluded by policy: the SDK request supplies instance-agent command details for remote execution",
	"generativeaisandbox.GenerativeAiSandboxClient.RunSandboxCommand":            "excluded by policy: the SDK request supplies a sandbox command payload for execution",
	"identitydomains.IdentityDomainsClient.GetSmtpCredential":                    "excluded by policy: the SDK response contains SMTP credential material",
	"iot.IotClient.InvokeRawCommand":                                             "excluded by policy: the SDK request supplies raw command details for remote execution",
	"secrets.SecretsClient.GetSecretBundle":                                      "excluded by policy: the SDK response contains secret bundle content",
	"secrets.SecretsClient.GetSecretBundleByName":                                "excluded by policy: the SDK response contains secret bundle content",
}
