# external-dns-webhook-abion

[ExternalDNS] makes Kubernetes resources discoverable via public DNS servers which allows you to control DNS records dynamically via Kubernetes 
resources in a DNS provider-agnostic way.
The external-dns-webhook-abion allows integrating [ExternalDNS] with [Abion] managed zones via the [Abion API].
[ExternalDNS] is, by default, aware of the records it is managing, therefore it can manage non-empty hosted zones. 
We strongly encourage you to set `--txt-owner-id` to a unique value that doesn't change for the lifetime of your cluster.

To be able to use external-dns-webhook-abion and manage your zones, you *must* have an Abion account to retrieve an Abion API key.
Contact [Abion] for help how to create an account and API key

# How it works

```mermaid
flowchart LR
    subgraph k8s[Kubernetes cluster]
        svc[Service / Ingress<br/>hostname: shop.example.com]
        secret[(Secret<br/>abion-credentials)]
        subgraph pod[external-dns pod]
            edns[ExternalDNS]
            webhook[external-dns-webhook-abion]
        end
    end

    abion[Abion API]
    dns[Abion DNS<br/>name servers]

    edns -- "1. Watch resources" --> svc
    webhook -- "2. Read API key" --> secret
    edns -- "3. GET /records" --> webhook
    webhook -- "4. List zones and records" --> abion
    edns -- "5. POST /records<br/>(create / update / delete)" --> webhook
    webhook -- "6. PATCH zone records" --> abion
    abion --> dns
```

1. [ExternalDNS] watches `Service` and `Ingress` resources for hostnames, e.g. `shop.example.com`.
2. The webhook runs as a sidecar in the ExternalDNS pod and reads the Abion API key from the `abion-credentials` `Secret`.
3. ExternalDNS asks the webhook for the current records.
4. The webhook fetches the zones (limited by `DOMAIN_FILTER`) and their records from the Abion API.
5. ExternalDNS compares desired and current records and sends the changes to the webhook.
6. The webhook patches the records in the matching zone, e.g. record `shop` in zone `example.com`. Zones are never 
   created by the webhook, they must already exist in [Abion Core]. Hostnames that don't belong to an existing zone are ignored.

# Docker images
Prebuilt docker images can be found on [Docker Hub]

# Release Docker images with GitHub Actions

The repository includes a GitHub Actions workflow at [.github/workflows/release-dockerhub.yml](.github/workflows/release-dockerhub.yml).
It publishes the Docker image to [Docker Hub] when a [GitHub release] is published, for example `1.0.3`.
The workflow only accepts tags matching `X.Y.Z`.
Use **Generate release notes** on the release page to list the merged pull requests, grouped by label as configured in [.github/release.yml](.github/release.yml).

The pushed Docker tag is the Git tag name. For a tag such as `1.0.3`, the workflow pushes:

- `abiondevelopment/external-dns-webhook-abion:1.0.3`
- `abiondevelopment/external-dns-webhook-abion:latest`

The workflow also attaches `external-dns-abion-values.yaml` to the GitHub release, with the image tag set to the release tag.

For local builds without an explicit tag override, the `Makefile` default is `dev`.

# Install external-dns-webhook-abion using Helm
Install external-dns and external-dns-webhook-abion using helm by following the guide below. The Helm chart values for 
external-dns-webhook-abion are attached to each [GitHub release], with the image tag set to that release. For additional configurable helm chart values,
please check the [kubernetes-sigs helm chart] config and for Abion webhook specific configuration: [Environment variables](#environment-variables). 

    # Create Abion API key secret
    kubectl create secret generic abion-credentials --from-literal=api-key='<EXAMPLE_PLEASE_REPLACE>'

    # Download the Helm values for the latest release
    curl -LO https://github.com/abiondevelopment/external-dns-webhook-abion/releases/latest/download/external-dns-abion-values.yaml

    # Install external-dns and external-dns-webhook-abion using helm 
    # Configure external-dns-abion-values according to requirements
    helm repo add external-dns https://kubernetes-sigs.github.io/external-dns/
    helm install external-dns-abion external-dns/external-dns -f external-dns-abion-values.yaml --version 1.24.0

# Upgrading to 2.0.0
Version 2.0.0 requires a newer external-dns Helm chart and changes how the webhook serves its health check.
Check the following before upgrading an existing installation:

1. **Upgrade the external-dns Helm chart to 1.15.0 or newer (1.24.0 recommended).**
   The webhook now serves `/healthz` on a separate port `8080` (`HEALTH_HOST`/`HEALTH_PORT`) and keeps its API on
   `localhost:8888`, as recommended by the [external-dns webhook provider docs]. Charts older than 1.15.0 probe port
   `8888` and the webhook container will keep restarting.
2. **Remove `SERVER_HOST=0.0.0.0` from your values.** It was only needed for the health probes in older charts and now
   exposes the unauthenticated webhook API to the cluster.
3. **Switch to the new annotation name.** external-dns 0.22.0 and newer (chart 1.24.0 installs 0.24.0) no longer reads
   annotations starting with `external-dns.alpha.kubernetes.io/`. It then thinks those services no longer need a DNS
   record and, with `policy: sync`, **deletes the record**. Use one of these ways to avoid that:
   - **Add the new annotation before upgrading.** Give each resource both annotations, e.g.
     `external-dns.alpha.kubernetes.io/hostname` and `external-dns.kubernetes.io/hostname` with the same value.
     Upgrade, then remove the old annotation.
   - **Or let external-dns read the old name for now.** Add this to your values, and remove it once all resources use
     the new annotation name:

         extraArgs:
           - --enable-legacy-annotation-prefix

4. **Use the values file from the GitHub release.** The image tag is no longer set in
   [deploy/external-dns-abion-values.yaml](deploy/external-dns-abion-values.yaml); the values file attached to each
   [GitHub release] has it set to that release.

If you are unsure, test the upgrade with `DRY_RUN=true` and `ABION_DEBUG=true` first: the webhook then logs the
changes it would make without applying them.

# Environment variables

The following environment variables are available for Abion External DNS Webhook:

| Variable             | Description                                                                                                                                    | Notes                |
|----------------------|------------------------------------------------------------------------------------------------------------------------------------------------|----------------------|
| ABION_API_KEY        | ABION API key. You *must* have an Abion account to retrieve an API key. Contact [Abion] for help how to create an account and API key.         | Mandatory            |
| ABION_API_HOST       | Base URL of the [Abion API].                                                                                                                   | Default: `https://api.abion.com` |
| DOMAIN_FILTER        | Comma-separated list of zones to manage (e.g. `example.com,other.com`). Supports exact zone names and wildcard patterns (`*.example.com` matches any subdomain such as `sub.example.com` or `deep.sub.example.com`, but not `example.com` itself). Exact entries use a fast path that skips listing all zones; wildcard entries require fetching all zones to match against. If unset, all accessible zones are fetched. | Default: (empty)     |
| DRY_RUN              | If set, changes won't be applied.                                                                                                              | Default: `false`     | 
| ABION_DEBUG          | Enables webhook debug messages.                                                                                                                | Default: `false`     |  
| LOG_FORMAT           | Specifies log format for webhook. Supported values are `text` or `json`                                                                        | Default: `text`      |  
| SERVER_HOST          | Webhook API hostname or IP address.                                                                                                            | Default: `localhost` |
| SERVER_PORT          | Webhook API port.                                                                                                                              | Default: `8888`      |
| HEALTH_HOST          | Health server hostname or IP address, serving `/healthz` for Kubernetes probes.                                                                | Default: `0.0.0.0`   |
| HEALTH_PORT          | Health server port.                                                                                                                            | Default: `8080`      |
| SERVER_READ_TIMEOUT  | Webhook ReadTimeout is the maximum duration for reading the entire request. A zero or negative value means there will be no timeout.           | Default: 0           |
| SERVER_WRITE_TIMEOUT | Webhook WriteTimeout is the maximum duration before timing out writes of the response. A zero or negative value means there will be no timeout | Default: 0           |
| ABION_API_TIMEOUT    | HTTP client timeout for calls from the webhook to the Abion API (e.g. `30s`, `1m`). A zero or negative value disables the timeout.                | Default: `5s`       |


# Test external-dns-webhook-abion in Minikube
    
    # Start minikube 
    minikube start --memory=4G
    
    # Build external-dns-webhook-abion docker image
    eval $(minikube docker-env)
    make build

    # Create Abion API KEY secret
    kubectl create secret generic abion-credentials --from-literal=api-key='<EXAMPLE_PLEASE_REPLACE>'

    # Install external-dns and external-dns-webhook-abion using helm with the locally built image
    helm repo add external-dns https://kubernetes-sigs.github.io/external-dns/
    helm install external-dns-abion external-dns/external-dns -f deploy/external-dns-abion-values.yaml --set provider.webhook.image.tag=dev --version 1.24.0

    # Test adding a service and verify the DNS records are configured as desired. 
    # Create a tunnel so the LoadBalancer service gets an external IP.
    # Run this in a separate terminal and keep it running while testing (it may ask for your password).
    # Without it the service stays at EXTERNAL-IP <pending> and external-dns has nothing to create.
    minikube tunnel

    # Make sure to update the `example.test.` value in the `external-dns.kubernetes.io/hostname` field for the example-service and make sure the apiKey/user has access to that zone. Then apply the service:   
    kubectl apply -f example/example-service.yaml

    # Go to Abion Core (https://app.abion.com) and login to verify the new records has been added. 

    # Remove the service and verify the records are removed
    kubectl delete service example-service

    # Go to Abion Core and login and verify the records have been removed from the zone. 
    
    # Uninstall external dns
    helm uninstall external-dns-abion


[Abion]: https://abion.com/
[Abion API]: https://demo.abion.com/pmapi-doc
[Abion Core]: https://app.abion.com
[Docker Hub]: https://hub.docker.com/r/abiondevelopment/external-dns-webhook-abion
[GitHub release]: https://github.com/abiondevelopment/external-dns-webhook-abion/releases
[ExternalDNS]: https://github.com/kubernetes-sigs/external-dns
[external-dns webhook provider docs]: https://kubernetes-sigs.github.io/external-dns/latest/docs/tutorials/webhook-provider/
[kubernetes-sigs helm chart]: https://github.com/kubernetes-sigs/external-dns/blob/master/charts/external-dns/README.md#values
