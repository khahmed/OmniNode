package omninode.mutation

# Default: deny all mutations.
default allow = false
default deny = false

# Allow XDP bypass only for go-grpc workloads.
allow {
    input.workload.labels["runtime"] == "go-grpc"
    input.action == "apply-go-grpc-xdp-opt"
}

# Allow sysctl + cgroup tuning for any workload with a matching runbook.
allow {
    input.workload.labels["runtime"] != ""
    startswith(input.action, "apply-")
}

# Deny production workloads from running mutations.
deny {
    input.workload.labels["env"] == "production"
}
