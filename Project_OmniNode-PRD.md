# **Product Requirement Document (PRD): Project "OmniNode"**

## **1\. Product Overview & Vision**

OmniNode is a decentralized, autonomous infrastructure and workload management platform. Instead of relying on a centralized global scheduler and a dozen disparate node-level management agents, OmniNode utilizes an **autonomous routing fabric** to place workloads and a localized, specialized language model (SLM) control loop to dynamically configure the underlying host hardware.

The platform operates in two phases:

1. **Workload Routing & Placement:** A decentralized network of dynamically elected Queue Managers routes workloads down to optimal node pools using a capability-aware routing protocol inspired by BGP.  
2. **Dynamic Host Evolution & Optimization:** Local node harnesses ingest the workload, query a shared GitOps-curated Knowledge Base, and dynamically mutate local kernel, storage, and networking layers (via eBPF, cgroups, etc.) to optimize execution.

## **2\. Core Architectural Pillars**

\+-----------------------------------------------------------------------+  
|                    Phase 1: Workload Ingress                          |  
\+-----------------------------------------------------------------------+  
                                    |  
                                    v  
\+-----------------------------------------------------------------------+  
|              Decentralized Queue Manager Routing Fabric               |  
|    \[Regional QM\] \<---BGP-inspired---\> \[Rack QM\] \<---Handshake---\>     |  
\+-----------------------------------------------------------------------+  
                                    |  
                                    v  
\+-----------------------------------------------------------------------+  
|                 Phase 2: Local Node Configuration                     |  
\+-----------------------------------------------------------------------+  
                                    |  
                                    v  
\+-----------------------------------------------------------------------+  
|                     OmniNode Harness Control Loop                     |  
|                                                                       |  
|  \+--------------------+                   \+--------------------+      |  
|  |   Reasoning Loop   | \----------------\> | Verification Engine|      |  
|  | (Coding/SRE Agent) |                   |  (Policy/Dry-Run)  |      |  
|  \+--------------------+                   \+--------------------+      |  
|       ^          ^                                  |                 |  
|       | Telemetry| Local RAG                        | Safe Apply      |  
|       v          v                                  v                 |  
|  \+-----------------------------------------------------------------+  |  
|  |                     System Abstraction Layer                    |  |  
|  |           (OCI Runtime, eBPF Compiler, Storage Engine)          |  |  
|  \+-----------------------------------------------------------------+  |  
\+-----------------------------------------------------------------------+  
                                    ^  
                                    | Read/Write  
                                    v  
\+-----------------------------------------------------------------------+  
|             GitOps Human-Curated Vector Knowledge Base                 |  
|    (Scheduling Policies, Telemetry Signatures, Warm Pool Layouts)     |  
\+-----------------------------------------------------------------------+

### **Module 1 through 3: Core Node Infrastructure**

*(Maintained from previous specification: System Abstraction Layer, Code Generation Workspace, and the open policy agent \[OPA\] based Verification & Guardrail Engine).*

### ***Module 1: The System Abstraction Layer (SAL)***

*The agent does not run raw, arbitrary bash commands directly on the host system. The harness exposes a typed set of APIs (gRPC/Local Unix Sockets) that represent system primitives (Workload, Network, Storage).*

The SAL includes a **self-contained OCI container runtime** that downloads, caches, and launches unmodified container images from any OCI-compatible registry. The runtime uses no external daemon — it pulls images via the `go-containerregistry` library, extracts layers with native whiteout resolution, and manages container lifecycle through direct `runc` invocations. This allows the node to run any standard OCI workload (Docker images, distroless containers, etc.) without requiring Docker or containerd to be installed on the host.

### ***Module 2: The Code Generation & Evolution Workspace***

*A highly secure, isolated scratchpad directory where the agent generates, tests, and version-controls its own system management modules (written in Go or Python) into a local Git repository.*

### ***Module 3: The Verification & Guardrail Engine***

*A deterministic gatekeeper that inspects the agent's proposed actions using Static Analysis, Open Policy Agent (OPA) validation, and Canary Execution constraints before altering host state.*

### ***Module 4: Hierarchical Topology & Consensus Engine***

*Utilizes a localized peer-to-peer coordination mesh (e.g., Raft) to dynamically elect a **Rack Leader** among homogeneous hardware nodes, consolidating code evolution and minimizing redundancy.*

### ***Module 5: Autonomic Knowledge Exchange (AKE)***

*A hierarchical, decentralized Vector Knowledge Base (Distributed RAG) allowing nodes to query, share, and reuse successful operational runbooks and eBPF tracing scripts across L1 (Local), L2 (Rack), and L3 (Datacenter) tiers.*

### **Module 4: Decentralized Queue Management & Routing Fabric (REVISED)**

Replaces centralized scheduling with a peer-to-peer, hierarchical topology of dynamically elected **Queue Managers (QMs)** operating at Regional, Datacenter, Room, and Rack boundaries.

* **Capability Vector Routing Protocol (CVRP):** Inspired by BGP, QMs advertise path vectors and local aggregate capabilities (e.g., *"Rack 4 has 8x available H100 GPUs and low-latency NVMe fabric"*).  
* **Workload Path Selection:** When a user submits a workload (a pod, deployment, or training job), regional QMs evaluate path advertisements and sequentially route the workload downward through the hierarchy until it arrives at a specific target rack's queue manager.

### **Module 5: GitOps-Driven Autonomic Knowledge Base (REVISED)**

The system's collective intelligence is managed via a GitOps repository that human operators can directly edit, version, and audit.

* **Unified Knowledge Schema:** Captures scheduling constraints, hardware optimization configurations, and operational runbooks.  
* **Human-in-the-Loop GitOps Workflow:** \* Humans can write declarative files or markdown runbooks detailing best practices (e.g., specifying that Go backends require an eBPF network patch and XDP bypass).  
  * Automated pipelines convert these definitions into vector embeddings and distribute them to the local node caches.  
  * When agents invent novel fixes in Dev, they cut a Pull Request to this repo, allowing humans to review, modify, and merge the code before it propagates.

### **Module 6: Environment & Promotion Gateway (NEW)**

This module dictates how the local agent control loop behaves based on the cluster's lifecycle profile and manages the lifecycle of AI-generated assets as they transition toward mission-critical environments.

* **Environment Context Injection:** During bootstrap, the harness is explicitly assigned an environment profile: `Development`, `Staging`, or `Production`.  
* **Risk & Regression Scoring Engine:** An internal statistical engine that calculates a **Confidence Score (CS)** and a **Likelihood of Regression (LoR)** for any newly evolved script or knowledge base entry based on canary run data, resource deltas, and execution stability.

### **Module 6: Warm Node-Pool Allocator**

To eliminate the latency overhead of repeatedly rebuilding hardware configurations (e.g., re-allocating hugepages, re-compiling eBPF pipelines, re-mounting isolated storage volumes), the system maintains fluidly sized, pre-configured server pools.

* **Predictive Grooming:** The local Rack Leader analyzes historical workload trends from the Knowledge Base and instructs idle nodes to pre-configure themselves into specific "workload personas" (e.g., maintaining 3 nodes tuned as "Go-Backend Optimized" and 5 nodes as "Distributed Database Optimized").  
* **Image Pre-Pulling:** Each persona pre-populates its local OCI image cache with the container images commonly routed to that pool. When a matching workload arrives, execution begins with zero image-pull latency.  
* **Instant Handshake:** When the Queue Manager routes a matching workload to the node, execution begins instantly with zero provisioning warm-up time.

## **3\. Functional Requirements**

### **3.1 Two-Phase Scheduling Workflow** 

* **Requirement:** Workload placement and hardware optimization must be decoupled into independent, sequenced phases.  
* **Execution Flow:**  
  * **Phase 1 (Placement):** The workload abstraction is evaluated by the CVRP network. The local Rack QM accepts the workload and hands it to a selected node inside an appropriately tuned Warm Node Pool.  
  * **Phase 2 (Tailored Optimization):** If the workload contains specific high-level intent or labels (e.g., `runtime: go-grpc`), the node's OmniNode harness checks the Knowledge Base for specialized patches. It applies fine-grained configurations (such as modifying `sysctl` parameters, cgroup limits, or loading specialized eBPF socket-filtering hooks) to maximize performance.

### **3.2 Dynamic Abstraction Evolution (NEW)**

* **Requirement:** The workload abstractions accepted by the Queue Managers (e.g., Pod-like or Job-like structures) must be mutable based on site profiles.  
* **Agent Action:** If a datacenter evolves to run highly specialized tensor-streaming jobs that standard Kubernetes-like abstractions model poorly, the OmniNode agents can propose an extended schema definition to the local Queue Managers and the GitOps Knowledge Base, dynamically expanding the cluster's API vocabulary.

### **1 Lifecycle Behavioral Matrices (NEW)**

* **Requirement:** The OmniNode harness must throttle its operational autonomy based on the target environment profile.

| Environment | Autonomy Level | Self-Mutation Policy | SRE Reporting / Interface |
| ----- | ----- | ----- | ----- |
| **Development** | **High** | Full dynamic live patching allowed; high risk tolerance for experimentation. | **Weekly Operational Digest:** Async natural-language summary of optimizations, auto-generated code modules, and resource savings. |
| **Staging** | **Medium** | Automated execution of pre-validated fixes; mutations restricted to sandboxed components. | **GitOps Draft Pipeline:** Auto-generates Pull Requests to a central staging repo for unexpected fixes; human-triggered execution. |
| **Production** | **Low / Passive** | Strict Read-Only tuning or execution of globally signed/promoted code blocks. Zero raw code generation allowed at runtime. | **Strict GitOps Pipeline:** Changes must be proposed as a declarative commit to an upstream Git repo. Requires human SRE approval/merge. |

### **3.2 Cross-Environment Knowledge Promotion Pipeline (NEW)**

* **Requirement:** The platform must provide an automated pipeline to promote validated code and knowledge from Dev to Staging, and Staging to Production.  
* **Agent Action:** 1\. **Harvesting (Dev):** When an agent in a Dev rack discovers a highly effective tuning script (e.g., resolving a database disk contention issue) and achieves an `outcome_score > 0.95` over a 7-day period, the Rack Leader flags this asset. 2\. **Risk Assessment:** The agent builds a **Promotion Profile** consisting of the generated Go source code, the target eBPF hooks, an OPA safety report, and an AI-generated impact analysis outlining the likelihood of regression. 3\. **Staging Promotion:** The Datacenter Coordinator automatically cuts a Pull Request to the centralized Staging Infrastructure Git repository, appending the Promotion Profile. 4\. **Production Readiness:** Once validated under synthetic load in Staging, the system calculates the final Confidence Score. If the asset meets the production threshold, it is signed, immutable, and added to the Production L3 Knowledge Base, making it available as a trusted, static runbook for production agents.

## **4\. Non-Functional Requirements & Constraints**

### **4.1 Convergence Time and Loop Protection**

* Because the Queue Managers use a BGP-like protocol, the CVRP mesh must implement strict loop-prevention mechanisms (similar to AS-Path tracking) to prevent workloads from endlessly bouncing between data centers or rooms during high-chatter states or network partitions.  
* Route convergence across 10,000 nodes must occur in under **3 seconds** during normal operation.

### **4.2 Immutable Safe-State Default**

* If an agent pulls a human-edited configuration from the GitOps Knowledge Base that triggers a kernel panic or isolated network loss during the Phase 2 optimization step, the node must immediately execute an atomic rollback to the baseline hardware profile and mark that specific Knowledge Base entry as compromised for its local hardware ID.

### **4.3 Resource Isolation (The Tax)**

* The agent and its local SLM context loop must not consume more than **5% of total node CPU** and **2GB of RAM**.

### **4.4 Deterministic Escrow / Safe Mode**

* If a production agent detects an anomaly but possesses no matching, pre-promoted runbook in its local or L3 cache, it is **strictly forbidden from inventing new code**. It must trigger standard alerting pipelines, dump the local telemetry signature for human analysis, and enter a passive telemetry-gathering state.

