package main

import (
	"fmt"
	"math"
	"os"
	"strconv"

	"github.com/fatih/color"
	"github.com/manifoldco/promptui"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// Check https://access.redhat.com/documentation/en-us/red_hat_advanced_cluster_management_for_kubernetes/2.9/html/clusters/cluster_mce_overview#hosted-sizing-guidance
// for more details on the sizing guidance

// TODO Keep in mind that this is based on performance and scale regression fitting and is subject to change in the future as more testing
// is done and more data is collected
const (
	controlPlaneCPU     float64 = 8   // CPUs required for OpenShift Control Plane
	controlPlaneMemory  float64 = 2.5 // GB Memory for OpenShift Control Plane
	controlPlanePods    float64 = 40  // In case of no infra nodes we consider a worst case of hosting everying on master nodes
	cpuRequestPerHCP    float64 = 5   // CPUs required per HCP
	memoryRequestPerHCP float64 = 18  // GB memory required per HCP
	podsPerHCP          float64 = 75  // Pods per HCP

	incrementalCPUUsagePer1KQPS float64 = 9.0 // Incremental CPU usage per 1K QPS
	incrementalMemUsagePer1KQPS float64 = 2.5 // Incremental Memory usage per 1K QPS

	idleCPUUsage    float64 = 2.9  // Idle CPU usage (unit vCPU)
	idleMemoryUsage float64 = 11.1 // Idle memory usage (unit GiB)
)

type ServerResources struct {
	WorkerCPUs            float64
	WorkerMemory          float64
	MaxPods               float64
	PodCount              float64
	APIRate               float64
	EtcdStorage           float64
	MaxHCPs               float64
	UseLoadBased          bool
	ControlPlaneColocated bool //indicates whether you are using master nodes to schedule HCPs in order to also consider hosting cluster CPs load
	ContainsWorkloads     bool
	CalculationMethod     int
	HCPlimit              string
	totalNodes            float64
	totalHCPs             float64
}

// Config represents the YAML configuration file structure
type Config struct {
	Mode               string             `yaml:"mode"`               // "standard" or "reverse"
	CalculationMethod  string             `yaml:"calculation_method"` // "request" or "load"
	Worker             WorkerConfig       `yaml:"worker"`
	Cluster            ClusterConfig      `yaml:"cluster"`
	APIRate            float64            `yaml:"api_rate,omitempty"`
	ControlPlaneColocated bool            `yaml:"control_plane_colocated"`
	AdditionalWorkloads AdditionalWorkloads `yaml:"additional_workloads,omitempty"`
}

type WorkerConfig struct {
	CPUs     float64 `yaml:"cpus"`
	Memory   float64 `yaml:"memory"`
	MaxPods  float64 `yaml:"max_pods"`
}

type ClusterConfig struct {
	PodCount  float64 `yaml:"pod_count"`
	NumNodes  float64 `yaml:"num_nodes,omitempty"`  // for standard mode
	NumHCPs   float64 `yaml:"num_hcps,omitempty"`   // for reverse mode
}

type AdditionalWorkloads struct {
	Enabled bool    `yaml:"enabled"`
	CPUs    float64 `yaml:"cpus,omitempty"`
	Memory  float64 `yaml:"memory,omitempty"`
	Pods    float64 `yaml:"pods,omitempty"`
}

// Linear regression constants for ETCD storage calculation derived from performance and scale regression fitting
const (
	etcdStorageSlope  float64 = 6.66e-4
	etcdStorageOffset float64 = 0.103
)

func calculateETCDStorage(podCount float64) float64 {
	return etcdStorageSlope*podCount + etcdStorageOffset
}

func getApiRate() float64 {
	green := color.New(color.FgGreen)

	italicGreen := green.Add(color.Italic)
	italicGreen.Println("❗️Hint 1: Run the following query in an existing cluster to estimate your QPS:")
	italicGreen.Println(`sum(rate(apiserver_request_total{namespace=~"clusters-$name*"}[2m])) by (namespace)`)
	italicGreen.Println("❗Hint 2: Low: 0-1000 QPS, Medium: 1000-5000 QPS, High: 5000-10000 QPS, Very High: 10000-20000 QPS")

	return promptForInput("Enter the estimated API rate (QPS)")
}

func calculateRequiredNodes(MaxHCPs, workerCPUs, workerMemory, additionalWorkloadsCPUs, additionalWorkloadsMemory, additionalWorkloadsPods, maxPods, apiRate float64, controlPlaneColocated bool, useLoadBased bool) (float64, string) {
	//print all values for debugging
	fmt.Printf("MaxHCPs: %f\n", MaxHCPs)
	fmt.Printf("workerCPUs: %f\n", workerCPUs)
	fmt.Printf("workerMemory: %f\n", workerMemory)
	fmt.Printf("workloadCPUs: %f\n", additionalWorkloadsCPUs)
	fmt.Printf("workloadMemory: %f\n", additionalWorkloadsMemory)
	fmt.Printf("workerPods: %f\n", additionalWorkloadsPods)
	fmt.Printf("maxPods: %f\n", maxPods)
	fmt.Printf("apiRate: %f\n", apiRate)
	fmt.Printf("controlPlaneColocated: %t\n", controlPlaneColocated)
	fmt.Printf("Using Load-based: %t\n", useLoadBased)

	//we subtract additional workloads on the node
	additionalCPULoad := additionalWorkloadsCPUs
	additionalMemoryLoad := additionalWorkloadsMemory
	additionalPods := additionalWorkloadsPods
	if controlPlaneColocated {
		//we factor in controlPlan resource usage
		additionalCPULoad = additionalCPULoad + controlPlaneCPU
		additionalMemoryLoad = additionalMemoryLoad + controlPlaneMemory
		additionalPods = additionalPods + controlPlanePods
	}
	fmt.Printf("additionalCPULoad: %f\n", additionalCPULoad)
	fmt.Printf("additionalMemoryLoad: %f\n", additionalMemoryLoad)
	fmt.Printf("additionalPods: %f\n", additionalPods)

	minNodesByCPU := ((MaxHCPs * cpuRequestPerHCP) + additionalCPULoad) / workerCPUs
	minNodesByMemory := ((MaxHCPs * memoryRequestPerHCP) + additionalMemoryLoad) / workerMemory
	minNodesByPods := ((podsPerHCP * MaxHCPs) + additionalPods) / maxPods

	var minNodesByCPUUsage, minNodesByMemoryUsage float64
	if useLoadBased {
		minNodesByCPUUsage = ((apiRate / 1000) * incrementalCPUUsagePer1KQPS) / (workerCPUs - idleCPUUsage)
		minNodesByMemoryUsage = ((apiRate / 1000) * incrementalMemUsagePer1KQPS) / (workerMemory - idleMemoryUsage)
	} else {
		minNodesByCPUUsage = minNodesByCPU
		minNodesByMemoryUsage = minNodesByMemory
	}

	// Return the maximum of all the calculated values (this is the minimum number of nodes required)
	// This considers the most constrained resource as the limiting factor (e.g., CPU, Memory, Pods, etc.)
	minNodes := math.Max(math.Max(minNodesByCPU, math.Max(minNodesByCPUUsage, math.Max(minNodesByMemory, math.Max(minNodesByMemoryUsage, minNodesByPods)))), 3)

	limitHCP := "K8s quorum"
	// Return which resources is limiting the maximum number of HCPs that can be hosted
	if minNodesByCPUUsage == minNodes || minNodesByCPU == minNodes {
		limitHCP = "CPU"
	}
	if minNodesByMemory == minNodes || minNodesByMemoryUsage == minNodes {
		limitHCP = "Memory"
	}
	if minNodesByPods == minNodes {
		limitHCP = "Pods"
	}

	//we must round up to the first number divisible by 3
	minNodes = math.Ceil(minNodes/3) * 3

	return minNodes, limitHCP
}

func calculateMaxHCPs(workerCPUs, workerMemory, maxPods, apiRate float64, useLoadBased bool) (float64, string) {
	//print all values for debugging
	fmt.Printf("workerCPUs: %f\n", workerCPUs)
	fmt.Printf("workerMemory: %f\n", workerMemory)
	fmt.Printf("maxPods: %f\n", maxPods)
	fmt.Printf("apiRate: %f\n", apiRate)
	fmt.Printf("Using Load-based: %t\n", useLoadBased)

	var limitHCP string

	maxHCPsByCPU := (workerCPUs - controlPlaneCPU) / cpuRequestPerHCP
	maxHCPsByMemory := (workerMemory - controlPlaneMemory) / memoryRequestPerHCP
	maxHCPsByPods := maxPods / podsPerHCP

	var maxHCPsByCPUUsage, maxHCPsByMemoryUsage float64
	if useLoadBased {
		maxHCPsByCPUUsage = workerCPUs / (idleCPUUsage + (apiRate/1000)*incrementalCPUUsagePer1KQPS)
		maxHCPsByMemoryUsage = workerMemory / (idleMemoryUsage + (apiRate/1000)*incrementalMemUsagePer1KQPS)
	} else {
		maxHCPsByCPUUsage = maxHCPsByCPU
		maxHCPsByMemoryUsage = maxHCPsByMemory
	}

	// Return the minimum of all the calculated values (this is the maximum number of HCPs that can be hosted)
	// This considers the most constrained resource as the limiting factor (e.g., CPU, Memory, Pods, etc.)
	minHCPs := math.Min(maxHCPsByCPU, math.Min(maxHCPsByCPUUsage, math.Min(maxHCPsByMemory, math.Min(maxHCPsByMemoryUsage, maxHCPsByPods))))

	// Return which resources is limiting the maximum number of HCPs that can be hosted
	if maxHCPsByCPUUsage == minHCPs || maxHCPsByCPU == minHCPs {
		limitHCP = "CPU"
	}
	if maxHCPsByMemory == minHCPs || maxHCPsByMemoryUsage == minHCPs {
		limitHCP = "Memory"
	}
	if maxHCPsByPods == minHCPs {
		limitHCP = "Pods"
	}

	return minHCPs, limitHCP
}

func promptForInput(promptLabel string) float64 {
	prompt := promptui.Prompt{
		Label: promptLabel,
		Validate: func(input string) error {
			if _, err := strconv.ParseFloat(input, 64); err != nil {
				return fmt.Errorf("invalid number")
			}
			return nil
		},
	}

	result, err := prompt.Run()
	if err != nil {
		fmt.Printf("Prompt failed %v\n", err)
		os.Exit(1)
	}

	value, _ := strconv.ParseFloat(result, 64)
	return value
}

func promptForSelection(promptLabel string, items []string) int {
	prompt := promptui.Select{
		Label: promptLabel,
		Items: items,
	}

	_, result, err := prompt.Run()
	if err != nil {
		fmt.Printf("Prompt failed %v\n", err)
		os.Exit(1)
	}

	for i, item := range items {
		if item == result {
			return i
		}
	}
	return -1
}

var reverseMode bool
var discoverMode bool
var configFile string

func init() {
	rootCmd.PersistentFlags().BoolVarP(&discoverMode, "discover", "d", false, "Run the application in discover mode")
	rootCmd.PersistentFlags().BoolVarP(&reverseMode, "reverse", "r", false, "Run the application in reverse mode")
	rootCmd.PersistentFlags().StringVarP(&configFile, "config", "c", "", "Path to YAML configuration file")
}

// loadConfig reads and parses the YAML configuration file
func loadConfig(filename string) (*Config, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("failed to parse YAML: %w", err)
	}

	// Validate configuration
	if err := validateConfig(&config); err != nil {
		return nil, err
	}

	return &config, nil
}

// validateConfig validates the configuration values
func validateConfig(config *Config) error {
	if config.Mode != "standard" && config.Mode != "reverse" {
		return fmt.Errorf("invalid mode: %s (must be 'standard' or 'reverse')", config.Mode)
	}

	if config.CalculationMethod != "request" && config.CalculationMethod != "load" {
		return fmt.Errorf("invalid calculation_method: %s (must be 'request' or 'load')", config.CalculationMethod)
	}

	if config.Worker.CPUs <= 0 {
		return fmt.Errorf("worker.cpus must be greater than 0")
	}

	if config.Worker.Memory <= 0 {
		return fmt.Errorf("worker.memory must be greater than 0")
	}

	if config.Worker.MaxPods <= 0 {
		return fmt.Errorf("worker.max_pods must be greater than 0")
	}

	if config.Cluster.PodCount < 0 {
		return fmt.Errorf("cluster.pod_count must be non-negative")
	}

	if config.Mode == "standard" && config.Cluster.NumNodes <= 0 {
		return fmt.Errorf("cluster.num_nodes must be greater than 0 in standard mode")
	}

	if config.Mode == "reverse" && config.Cluster.NumHCPs <= 0 {
		return fmt.Errorf("cluster.num_hcps must be greater than 0 in reverse mode")
	}

	if config.CalculationMethod == "load" && config.APIRate <= 0 {
		return fmt.Errorf("api_rate must be greater than 0 when using load-based calculation")
	}

	if config.AdditionalWorkloads.Enabled {
		if config.AdditionalWorkloads.CPUs < 0 {
			return fmt.Errorf("additional_workloads.cpus must be non-negative")
		}
		if config.AdditionalWorkloads.Memory < 0 {
			return fmt.Errorf("additional_workloads.memory must be non-negative")
		}
		if config.AdditionalWorkloads.Pods < 0 {
			return fmt.Errorf("additional_workloads.pods must be non-negative")
		}
	}

	return nil
}

// runWithConfig executes the application using the provided configuration
func runWithConfig(config *Config) {
	resources := ServerResources{
		WorkerCPUs:            config.Worker.CPUs,
		WorkerMemory:          config.Worker.Memory,
		MaxPods:               config.Worker.MaxPods,
		PodCount:              config.Cluster.PodCount,
		APIRate:               config.APIRate,
		UseLoadBased:          config.CalculationMethod == "load",
		ControlPlaneColocated: config.ControlPlaneColocated,
		ContainsWorkloads:     config.AdditionalWorkloads.Enabled,
	}

	yellow := color.New(color.FgYellow)
	italicYellow := yellow.Add(color.Italic)

	if config.Mode == "reverse" {
		resources.totalHCPs = config.Cluster.NumHCPs

		additionalWorkloadsCPUs := 0.0
		additionalWorkloadsMemory := 0.0
		additionalWorkloadsPods := 0.0

		if config.AdditionalWorkloads.Enabled {
			additionalWorkloadsCPUs = config.AdditionalWorkloads.CPUs
			additionalWorkloadsMemory = config.AdditionalWorkloads.Memory
			additionalWorkloadsPods = config.AdditionalWorkloads.Pods
		}

		resources.totalNodes, resources.HCPlimit = calculateRequiredNodes(
			resources.totalHCPs,
			resources.WorkerCPUs,
			resources.WorkerMemory,
			additionalWorkloadsCPUs,
			additionalWorkloadsMemory,
			additionalWorkloadsPods,
			resources.MaxPods,
			resources.APIRate,
			resources.ControlPlaneColocated,
			resources.UseLoadBased)

		resources.EtcdStorage = calculateETCDStorage(resources.PodCount)

		// Print the results
		italicYellow.Printf("Estimated minimum infra nodes that are required in the hosting cluster: %.2f\n", math.Floor(resources.totalNodes))
		italicYellow.Printf("Estimated HCP ETCD Storage Requirement: %.3f GiB\n", resources.EtcdStorage)
		italicYellow.Printf("Limiting Resource: %s\n", resources.HCPlimit)
	} else {
		// Standard mode
		resources.totalNodes = config.Cluster.NumNodes

		resources.MaxHCPs, resources.HCPlimit = calculateMaxHCPs(resources.WorkerCPUs, resources.WorkerMemory, resources.MaxPods, resources.APIRate, resources.UseLoadBased)
		resources.EtcdStorage = calculateETCDStorage(resources.PodCount)
		resources.totalHCPs = resources.totalNodes * math.Floor(resources.MaxHCPs)

		// Print the results
		italicYellow.Printf("Maximum HCPs that can be hosted per node: %.2f\n", math.Floor(resources.MaxHCPs))
		italicYellow.Printf("Estimated HCPs that can be hosted in the hosting cluster: %.2f\n", math.Floor(resources.totalHCPs))
		italicYellow.Printf("Estimated HCP ETCD Storage Requirement: %.3f GiB\n", resources.EtcdStorage)
		italicYellow.Printf("Limiting Resource: %s\n", resources.HCPlimit)
	}
}

var rootCmd = &cobra.Command{
	Use:   "hcp-sizer",
	Short: "An HCP Sizing Calculator based on Science!",
	Run: func(cmd *cobra.Command, args []string) {
		// If config file is provided, use config-based mode
		if configFile != "" {
			config, err := loadConfig(configFile)
			if err != nil {
				fmt.Printf("Error loading config: %v\n", err)
				os.Exit(1)
			}
			runWithConfig(config)
			return
		}

		resources := ServerResources{}
		if reverseMode {
			// In this mode we request the number of required HCPs and we provide an estimate for dedicated infra nodes
			// add flag for command
			resources.totalHCPs = promptForInput("Enter the number of HCPs you plan to have in your hosting cluster")
			resources.WorkerCPUs = promptForInput("Enter the number of vCPUs on the worker node")
			resources.WorkerMemory = promptForInput("Enter the memory (in GiB) on the worker node")

			additionalWorkloadsCPUs := 0.0
			additionalWorkloadsMemory := 0.0
			additionalWorkloadsPods := 0.0
			resources.ContainsWorkloads = promptForSelection("Are you colocating additional workloads (ACM, Quay, Argo, ...) on the nodes?", []string{"Yes", "No"}) == 0
			if resources.ContainsWorkloads {
				additionalWorkloadsCPUs = promptForInput("Enter the number of total vCPUs consumption of the additional infra workloads")
				additionalWorkloadsMemory = promptForInput("Enter the number of total Memory(in GiB) consumption of the additional infra workloads")
				additionalWorkloadsPods = promptForInput("Enter the number Pods of the additional infra workloads")
			}

			resources.ControlPlaneColocated = promptForSelection("Are you colocating control planes of the hosting cluster?", []string{"Yes", "No"}) == 0
			resources.MaxPods = promptForInput("Enter the maximum number of pods on the worker node (usually 250 or 500)")
			resources.PodCount = promptForInput("Enter the number of pods you plan to run on your cluster (for ETCD storage calculation)")

			// load-based is preferred when data about QPS is available (e.g. from an existing cluster)
			resources.CalculationMethod = promptForSelection("Select Calculation Method", []string{"Request-Based", "Load-Based"})
			resources.UseLoadBased = resources.CalculationMethod == 1
			if resources.UseLoadBased {
				resources.APIRate = getApiRate()
			}

			resources.totalNodes, resources.HCPlimit = calculateRequiredNodes(
				resources.totalHCPs,
				resources.WorkerCPUs,
				resources.WorkerMemory,
				additionalWorkloadsCPUs,
				additionalWorkloadsMemory,
				additionalWorkloadsPods,
				resources.MaxPods,
				resources.APIRate,
				resources.ControlPlaneColocated,
				resources.UseLoadBased)

			resources.EtcdStorage = calculateETCDStorage(resources.PodCount)
			yellow := color.New(color.FgYellow)
			italitYellow := yellow.Add(color.Italic)

			// Print the results
			italitYellow.Printf("Estimated minimum infra nodes that are required in the hosting cluster: %.2f\n", math.Floor(resources.totalNodes))
			italitYellow.Printf("Estimated HCP ETCD Storage Requirement: %.3f GiB\n", resources.EtcdStorage)
			italitYellow.Printf("Limiting Resource: %s\n", resources.HCPlimit)
		} else {
			if discoverMode {
				clientset, err := InitializeKubernetesClientForExternalUse()
				if err != nil {
					fmt.Println("Failed to initialize Kubernetes client:", err)
					os.Exit(1)
				}

				nodeResources, err := FetchClusterDataTwo(clientset)
				if err != nil {
					fmt.Println("Failed to fetch data from Kubernetes cluster:", err)
					os.Exit(1)
				}

				// for simplicity, let's pick the first node we see
				resources.WorkerCPUs = nodeResources[0].CPU
				resources.WorkerMemory = nodeResources[0].Memory
				resources.MaxPods = float64(nodeResources[0].MaxPods)
				resources.PodCount = promptForInput("Enter the number of pods you plan to run on your cluster (for ETCD storage calculation)")
				resources.totalNodes = promptForInput("Enter the number nodes you plan to have in your hosting cluster")
				resources.CalculationMethod = promptForSelection("Select Calculation Method", []string{"Request-Based", "Load-Based"})
				resources.UseLoadBased = resources.CalculationMethod == 1
			} else {
				// add flag for command
				resources.WorkerCPUs = promptForInput("Enter the number of vCPUs on the worker node")
				resources.WorkerMemory = promptForInput("Enter the memory (in GiB) on the worker node")
				resources.MaxPods = promptForInput("Enter the maximum number of pods on the worker node (usually 250 or 500)")
				resources.PodCount = promptForInput("Enter the number of pods you plan to run on your cluster (for ETCD storage calculation)")
				resources.totalNodes = promptForInput("Enter the number nodes you plan to have in your hosting cluster")
				resources.CalculationMethod = promptForSelection("Select Calculation Method", []string{"Request-Based", "Load-Based"})
				resources.UseLoadBased = resources.CalculationMethod == 1
			}
			// Check evaluation method, request-based or load-based (request is the more generic method)
			// load-based is preferred when data about QPS is available (e.g. from an existing cluster)
			if resources.UseLoadBased {
				green := color.New(color.FgGreen)

				italicGreen := green.Add(color.Italic)
				italicGreen.Println("❗️Hint 1: Run the following query in an existing cluster to estimate your QPS:")
				italicGreen.Println(`sum(rate(apiserver_request_total{namespace=~"clusters-$name*"}[2m])) by (namespace)`)
				italicGreen.Println("❗Hint 2: Low: 0-1000 QPS, Medium: 1000-5000 QPS, High: 5000-10000 QPS, Very High: 10000-20000 QPS")

				resources.APIRate = promptForInput("Enter the estimated API rate (QPS)")
			}

			resources.MaxHCPs, resources.HCPlimit = calculateMaxHCPs(resources.WorkerCPUs, resources.WorkerMemory, resources.MaxPods, resources.APIRate, resources.UseLoadBased)
			resources.EtcdStorage = calculateETCDStorage(resources.PodCount)
			resources.totalHCPs = resources.totalNodes * math.Floor(resources.MaxHCPs)

			yellow := color.New(color.FgYellow)
			italitYellow := yellow.Add(color.Italic)

			// Print the results
			italitYellow.Printf("Maximum HCPs that can be hosted per node: %.2f\n", math.Floor(resources.MaxHCPs))
			italitYellow.Printf("Estimated HCPs that can be hosted in the hosting cluster: %.2f\n", math.Floor(resources.totalHCPs))
			italitYellow.Printf("Estimated HCP ETCD Storage Requirement: %.3f GiB\n", resources.EtcdStorage)
			italitYellow.Printf("Limiting Resource: %s\n", resources.HCPlimit)
		}
	},
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

}
