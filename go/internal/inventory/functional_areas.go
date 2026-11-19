package inventory

import "fmt"

const (
	AreaTenancyIAM      = "tenancy/IAM/governance/discovery"
	AreaCompute         = "compute/capacity"
	AreaComputeCapacity = AreaCompute
	AreaNetworking      = "networking/edge"
	AreaNetworkingEdge  = AreaNetworking
	AreaStorage         = "storage"
	AreaDelivery        = "containers/serverless/delivery"
	AreaDatabase        = "database/recovery"
	AreaObservability   = "observability/operations"
	AreaSecurity        = "security/key management"
	AreaCostAccounts    = "cost/accounts/marketplace"
	AreaDataSpecialized = "data/integration/AI/specialized"
)

// packageFunctionalAreas is an explicit map of every SDK service package in
// v65.131.0. New SDK packages must be reviewed and added deliberately.
var packageFunctionalAreas = map[string]string{
	// Tenancy, IAM, governance, and resource discovery.
	"accessgovernancecp":          AreaTenancyIAM,
	"apiaccesscontrol":            AreaTenancyIAM,
	"audit":                       AreaTenancyIAM,
	"delegateaccesscontrol":       AreaTenancyIAM,
	"governancerulescontrolplane": AreaTenancyIAM,
	"identity":                    AreaTenancyIAM,
	"identitydataplane":           AreaTenancyIAM,
	"identitydomains":             AreaTenancyIAM,
	"operatoraccesscontrol":       AreaTenancyIAM,
	"resourceanalytics":           AreaTenancyIAM,
	"resourcemanager":             AreaTenancyIAM,
	"resourcesearch":              AreaTenancyIAM,
	"servicecatalog":              AreaTenancyIAM,
	"servicemanagerproxy":         AreaTenancyIAM,
	"tenantmanagercontrolplane":   AreaTenancyIAM,

	// Compute and capacity.
	"autoscaling":            AreaCompute,
	"batch":                  AreaCompute,
	"capacitymanagement":     AreaCompute,
	"clusterplacementgroups": AreaCompute,
	"cloudmigrations":        AreaCompute,
	"computecloudatcustomer": AreaCompute,
	"computeinstanceagent":   AreaCompute,
	"desktops":               AreaCompute,
	"demandsignal":           AreaCompute,
	"limits":                 AreaCompute,
	"limitsincrease":         AreaCompute,
	"mngdmac":                AreaCompute,
	"ocvp":                   AreaCompute,
	"resourcescheduler":      AreaCompute,
	"vbsinst":                AreaCompute,

	// Networking and edge services.
	"apigateway":          AreaNetworking,
	"apiplatform":         AreaNetworking,
	"bastion":             AreaNetworking,
	"dns":                 AreaNetworking,
	"loadbalancer":        AreaNetworking,
	"networkfirewall":     AreaNetworking,
	"networkloadbalancer": AreaNetworking,
	"psa":                 AreaNetworking,
	"vnmonitoring":        AreaNetworking,
	"waa":                 AreaNetworking,
	"waas":                AreaNetworking,
	"waf":                 AreaNetworking,
	"zpr":                 AreaNetworking,

	// Storage services.
	"ddfs":              AreaStorage,
	"filestorage":       AreaStorage,
	"lustrefilestorage": AreaStorage,
	"objectstorage":     AreaStorage,

	// Containers, serverless, and software delivery.
	"artifacts":               AreaDelivery,
	"containerengine":         AreaDelivery,
	"containerinstances":      AreaDelivery,
	"containerregistry":       AreaDelivery,
	"devops":                  AreaDelivery,
	"fleetappsmanagement":     AreaDelivery,
	"fleetsoftwareupdate":     AreaDelivery,
	"functions":               AreaDelivery,
	"genericartifactscontent": AreaDelivery,
	"opa":                     AreaDelivery,
	"visualbuilder":           AreaDelivery,

	// Databases and recovery.
	"database":             AreaDatabase,
	"databasemanagement":   AreaDatabase,
	"databasemigration":    AreaDatabase,
	"databasetools":        AreaDatabase,
	"databasetoolsruntime": AreaDatabase,
	"dblm":                 AreaDatabase,
	"dbmulticloud":         AreaDatabase,
	"disasterrecovery":     AreaDatabase,
	"distributeddatabase":  AreaDatabase,
	"goldengate":           AreaDatabase,
	"mysql":                AreaDatabase,
	"nosql":                AreaDatabase,
	"psql":                 AreaDatabase,
	"recovery":             AreaDatabase,
	"redis":                AreaDatabase,

	// Observability and operations.
	"announcementsservice": AreaObservability,
	"apmconfig":            AreaObservability,
	"apmcontrolplane":      AreaObservability,
	"apmsynthetics":        AreaObservability,
	"apmtraces":            AreaObservability,
	"appmgmtcontrol":       AreaObservability,
	"cims":                 AreaObservability,
	"clusterhealth":        AreaObservability,
	"dashboardservice":     AreaObservability,
	"healthchecks":         AreaObservability,
	"jms":                  AreaObservability,
	"jmsjavadownloads":     AreaObservability,
	"jmsutils":             AreaObservability,
	"loganalytics":         AreaObservability,
	"logging":              AreaObservability,
	"loggingingestion":     AreaObservability,
	"loggingsearch":        AreaObservability,
	"managementagent":      AreaObservability,
	"managementdashboard":  AreaObservability,
	"monitoring":           AreaObservability,
	"opsi":                 AreaObservability,
	"osmanagementhub":      AreaObservability,
	"stackmonitoring":      AreaObservability,
	"workrequests":         AreaObservability,
	"wlms":                 AreaObservability,

	// Security and key management.
	"adm":                    AreaSecurity,
	"certificates":           AreaSecurity,
	"certificatesmanagement": AreaSecurity,
	"cloudguard":             AreaSecurity,
	"datasafe":               AreaSecurity,
	"keymanagement":          AreaSecurity,
	"lockbox":                AreaSecurity,
	"secrets":                AreaSecurity,
	"securityattribute":      AreaSecurity,
	"threatintelligence":     AreaSecurity,
	"vault":                  AreaSecurity,
	"vulnerabilityscanning":  AreaSecurity,

	// Cost, tenancy accounts, and marketplace.
	"budget":                       AreaCostAccounts,
	"ccdoffers":                    AreaCostAccounts,
	"costad":                       AreaCostAccounts,
	"licensemanager":               AreaCostAccounts,
	"marketplace":                  AreaCostAccounts,
	"marketplaceprivateoffer":      AreaCostAccounts,
	"marketplacepublisher":         AreaCostAccounts,
	"ociproductcatalog":            AreaCostAccounts,
	"onesubscription":              AreaCostAccounts,
	"optimizer":                    AreaCostAccounts,
	"ospgateway":                   AreaCostAccounts,
	"osubbillingschedule":          AreaCostAccounts,
	"osuborganizationsubscription": AreaCostAccounts,
	"osubsubscription":             AreaCostAccounts,
	"osubusage":                    AreaCostAccounts,
	"pss":                          AreaCostAccounts,
	"self":                         AreaCostAccounts,
	"usage":                        AreaCostAccounts,
	"usageapi":                     AreaCostAccounts,

	// Data, integration, AI, and specialized services.
	"aidataplatform":               AreaDataSpecialized,
	"aidocument":                   AreaDataSpecialized,
	"ailanguage":                   AreaDataSpecialized,
	"aispeech":                     AreaDataSpecialized,
	"aivision":                     AreaDataSpecialized,
	"analytics":                    AreaDataSpecialized,
	"bds":                          AreaDataSpecialized,
	"blockchain":                   AreaDataSpecialized,
	"cloudbridge":                  AreaDataSpecialized,
	"datacatalog":                  AreaDataSpecialized,
	"datacc":                       AreaDataSpecialized,
	"dataflow":                     AreaDataSpecialized,
	"dataintegration":              AreaDataSpecialized,
	"datalabelingservice":          AreaDataSpecialized,
	"datalabelingservicedataplane": AreaDataSpecialized,
	"datascience":                  AreaDataSpecialized,
	"dif":                          AreaDataSpecialized,
	"email":                        AreaDataSpecialized,
	"emaildataplane":               AreaDataSpecialized,
	"emwarehouse":                  AreaDataSpecialized,
	"events":                       AreaDataSpecialized,
	"fusionapps":                   AreaDataSpecialized,
	"gdp":                          AreaDataSpecialized,
	"generativeai":                 AreaDataSpecialized,
	"generativeaiagent":            AreaDataSpecialized,
	"generativeaiagentruntime":     AreaDataSpecialized,
	"generativeaidata":             AreaDataSpecialized,
	"generativeaiinference":        AreaDataSpecialized,
	"generativeaisandbox":          AreaDataSpecialized,
	"integration":                  AreaDataSpecialized,
	"iot":                          AreaDataSpecialized,
	"managedkafka":                 AreaDataSpecialized,
	"mediaservices":                AreaDataSpecialized,
	"modeldeployment":              AreaDataSpecialized,
	"multicloud":                   AreaDataSpecialized,
	"oce":                          AreaDataSpecialized,
	"ocicontrolcenter":             AreaDataSpecialized,
	"oda":                          AreaDataSpecialized,
	"ons":                          AreaDataSpecialized,
	"opensearch":                   AreaDataSpecialized,
	"queue":                        AreaDataSpecialized,
	"rover":                        AreaDataSpecialized,
	"sch":                          AreaDataSpecialized,
	"streaming":                    AreaDataSpecialized,

	// The core package mixes compute, network, and block-storage clients.
	// Each current core client is assigned separately below.
}

var clientFunctionalAreaOverrides = map[string]string{
	"core.BlockstorageClient":      AreaStorage,
	"core.ComputeClient":           AreaCompute,
	"core.ComputeManagementClient": AreaCompute,
	"core.VirtualNetworkClient":    AreaNetworking,
}

// AssignFunctionalAreas adds the reviewed domain for each SDK operation. A
// missing package or mixed-package client fails generation so SDK drift cannot
// silently move an operation into the wrong domain.
func AssignFunctionalAreas(operations []Operation) error {
	for i := range operations {
		operation := &operations[i]
		if area, ok := clientFunctionalAreaOverrides[operation.Package+"."+operation.Client]; ok {
			operation.FunctionalArea = area
			continue
		}
		if operation.Package == "core" {
			return fmt.Errorf("SDK client %s.%s has no functional area assignment", operation.Package, operation.Client)
		}
		area, ok := packageFunctionalAreas[operation.Package]
		if !ok {
			return fmt.Errorf("SDK package %q has no functional area assignment", operation.Package)
		}
		operation.FunctionalArea = area
	}
	return nil
}
