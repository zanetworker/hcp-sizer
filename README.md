
[![Release](https://github.com/zanetworker/hcp-sizer/actions/workflows/release_new.yaml/badge.svg)](https://github.com/zanetworker/hcp-sizer/actions/workflows/release_new.yaml)

# Hosted Control Plane Sizing Calculator

This repository contains a command-line tool for calculating the sizing requirements of self-managed hosted control planes (HCP) for Red Hat OpenShift.

The tool factors in CPU, memory, and ETCD storage based on the workload characteristics and the expected Queries Per Second (QPS) rate to the KubeAPI server to give you the best estimates based on studies performed by performance and scale teams.

## Features

- Calculate the maximum number of HCPs that can be hosted on a worker node.
- Estimate CPU and memory requirements based on request-based or load-based sizing methods.
- Estimate ETCD storage requirements based on the number of pods.


# Build with Go 

## Prerequisites

To use this tool, you need to have Go installed on your machine. Visit [Go's official documentation](https://golang.org/doc/install) for installation instructions.

## Usage

1. Clone the repository to your local machine.
2. Navigate to the cloned directory and build the tool with Go:

## Run in Manual Interactive Mode
```sh
go build -o hcp-sizer
```

3. Run the calculator `./hcp-sizer`
4. Follow the interactive prompts to enter your cluster's specifications and choose the calculation method.


## Run in Discovery Mode

The HCP Sizer application has a special '_discover_' mode, which allows it to _discover_ needed input from a cluster directly. In this mode, the application will automatically fetch data from a Kubernetes cluster and perform sizing calculations without interactive prompts. This is particularly useful for continuous monitoring or periodic data fetching scenarios.

### How to Enable Discovery Mode
To run the HCP Sizer in _discovery_ mode, use the -d or --discover flag when starting the application. Here's how you can do it:

```sh 
./hcp-sizer --discover
````

Or, using the shorthand flag version:
    
```sh
./hcp-sizer -d
``` 

### What Happens in discovery Mode

When running in daemon mode, the application performs the following actions:

* Initializes a connection to the Kubernetes cluster using the configured Kubernetes client.
* Fetches the current resource data (CPU, memory, and maximum pods) for nodes labeled as control-plane (`node-role.kubernetes.io/control-plane=`).
* Performs the sizing calculations based on the fetched data.
* Outputs the calculation results to the console.
* This process is done once, immediately after the application starts.
* Logging and Output

## Run in Reverse Mode

The HCP Sizer application has a special '_reverse_' mode, which allows it to be used to determine the minimum number of nodes required to host a certain amount of HCP with similar inputs request for the standard working mode.

### How to Start in Reverse Mode
To run the HCP Sizer in _reverse_ mode, use the -r or --reverse flag when starting the application. Here's how you can do it:

```sh 
./hcp-sizer --reverse
````

Or, using the shorthand flag version:
    
```sh
./hcp-sizer -r
```

## Run with YAML Configuration File

The HCP Sizer now supports a non-interactive mode where you can provide all parameters via a YAML configuration file. This is ideal for automation, CI/CD pipelines, or when you want to version-control your sizing configurations.

### How to Use Config Mode

To run the HCP Sizer with a YAML configuration file, use the `-c` or `--config` flag:

```sh
./hcp-sizer --config your-config.yaml
```

Or, using the shorthand flag version:

```sh
./hcp-sizer -c your-config.yaml
```

### Configuration File Format

The YAML configuration file supports both **standard mode** (calculate max HCPs) and **reverse mode** (calculate required nodes).

#### Example: Standard Mode Configuration

```yaml
# Calculate maximum HCPs that can be hosted
mode: "standard"
calculation_method: "request"  # or "load"

worker:
  cpus: 16
  memory: 64
  max_pods: 250

cluster:
  pod_count: 1000
  num_nodes: 10

control_plane_colocated: false

additional_workloads:
  enabled: false
```

#### Example: Reverse Mode Configuration

```yaml
# Calculate minimum nodes required
mode: "reverse"
calculation_method: "request"  # or "load"

worker:
  cpus: 16
  memory: 64
  max_pods: 250

cluster:
  pod_count: 1000
  num_hcps: 50

control_plane_colocated: false

additional_workloads:
  enabled: true
  cpus: 4
  memory: 16
  pods: 50
```

#### Example: Load-Based Calculation

```yaml
mode: "standard"
calculation_method: "load"

worker:
  cpus: 32
  memory: 128
  max_pods: 500

cluster:
  pod_count: 2000
  num_nodes: 6

api_rate: 5000  # Required for load-based calculation

control_plane_colocated: true
```

### Configuration Parameters

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `mode` | string | Yes | Either `"standard"` or `"reverse"` |
| `calculation_method` | string | Yes | Either `"request"` (resource requests) or `"load"` (QPS-based) |
| `worker.cpus` | number | Yes | Number of vCPUs on the worker node |
| `worker.memory` | number | Yes | Memory in GiB on the worker node |
| `worker.max_pods` | number | Yes | Maximum pods per node (usually 250 or 500) |
| `cluster.pod_count` | number | Yes | Total pods planned (for ETCD storage calculation) |
| `cluster.num_nodes` | number | Yes (standard mode) | Number of nodes in hosting cluster |
| `cluster.num_hcps` | number | Yes (reverse mode) | Number of HCPs to host |
| `api_rate` | number | Yes (if load-based) | API rate in QPS |
| `control_plane_colocated` | boolean | No | Whether control planes run on worker nodes (default: false) |
| `additional_workloads.enabled` | boolean | No | Whether additional workloads are present (default: false) |
| `additional_workloads.cpus` | number | No | Total vCPUs consumed by additional workloads |
| `additional_workloads.memory` | number | No | Total memory in GiB consumed by additional workloads |
| `additional_workloads.pods` | number | No | Total pods used by additional workloads |

### Example Configuration Files

Example configuration files are provided in the repository:
- `config-example-standard.yaml` - Standard mode with request-based calculation
- `config-example-reverse.yaml` - Reverse mode with additional workloads
- `config-example-load-based.yaml` - Load-based calculation example

# Use the release binaries


1. Go to the [release page](https://github.com/zanetworker/hcp-sizer/releases).
2. Download the binary for your OS.
3. Change permission on the binary e.g., hcp-calculator-darwin-amd64 `chmod +x hcp-calculator-darwin-amd64`
4. Run the calculator `./hcp-calculator-darwin-amd64`



## Estimating API server QPS for load-based Sizing

To accurately size your HCP using the `load-based` method, you'll need to estimate the QPS rate for your cluster. Run the following query on your existing cluster:

```sh
kubectl get --raw /metrics | grep -E 'apiserver_request_total|apiserver_request_duration_seconds_count'
```

or 

```sh
sum(rate(apiserver_request_total{}[2m])) by (namespace)
```
This Prometheus query will provide you with the rate of queries to your API server from your cluster, which informs sizer's load-based method.

### QPS Categories

Typical QPS categories are as follows for reference:

| Category  | Description     |
|-----------|-----------------|
| Low       | 0-500 QPS      |
| Medium    | 500-1000 QPS   |
| High      | 1000-5000 QPS  |

## Server Categories

Typical server categories are as follows for reference:

| **Category**            | **Description**                                                                                                               |
|-------------------------|-------------------------------------------------------------------------------------------------------------------------------|
| **Entry-Level Servers** | **CPU**: Typically 4 to 8 cores.<br/>**Memory**: Ranges from 8GB to 32GB of RAM.                                              |
| **Mid-Range Servers**   | **CPU**: Generally have between 12 to 24 cores.<br/>**Memory**: Equipped with 64GB to 256GB of RAM.                           |
| **High-End Servers**    | **CPU**: Could have 32 cores or more, potentially with multiple CPUs.<br/>**Memory**: From 256GB to several terabytes of RAM. |


# Demo
[HCP Sizer Demo](https://www.youtube.com/watch?v=Da95m8sZgEo)

# Contributing
Contributions to the HCP Sizing Calculator are welcome! Please read our contributing guidelines to get started.

# License
This tool is open source and available under the MIT License.

# Acknowledgments
This tool is a convinient wrapper around the [data and formulas](https://access.redhat.com/documentation/en-us/red_hat_advanced_cluster_management_for_kubernetes/2.9/html/clusters/cluster_mce_overview#hosted-sizing-guidance) provided by OpenShift Performance and Scale 


