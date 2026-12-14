import {
  useMutation,
  type UseMutationOptions,
  useQuery,
  type UseQueryOptions,
} from "@tanstack/react-query";

import type { ChartVersion, Release } from "../data/types";
import { isNewerVersion } from "../utils";

import apiService from "./apiService";
import type { LatestChartVersion } from "./interfaces";
import { getVersionManifestFormData } from "./shared";

export const HD_RESOURCE_CONDITION_TYPE = "hdHealth"; // it's our custom condition type, only one exists

export interface GetInstalledReleasesParams {
  context: string;
  offset?: number;
  limit?: number;
}

export function useGetInstalledReleases({
  context,
  offset,
  limit,
}: GetInstalledReleasesParams) {
  const params = new URLSearchParams();
  if (offset !== undefined) {
    params.set("offset", offset.toString());
  }
  if (limit !== undefined) {
    params.set("limit", limit.toString());
  }
  const queryString = params.toString();
  const url = `/api/helm/releases${queryString ? `?${queryString}` : ""}`;

  return useQuery<Release[]>({
    queryKey: ["installedReleases", context, offset, limit],
    queryFn: () =>
      apiService.fetchWithSafeDefaults<Release[]>({
        url,
        fallback: [],
      }),
    placeholderData: (prev, prevQuery) =>
      prevQuery?.queryKey[1] === context ? prev : undefined,
    retry: false,
  });
}

export interface ReleaseManifest {
  apiVersion: string;
  kind: string;
  metadata: {
    name: string;
    namespace: string;
    labels: Record<string, string>;
  };
  spec: {
    replicas: number;
    selector: Record<string, string>;
    template: {
      metadata: {
        labels: Record<string, string>;
      };
      spec: {
        containers: {
          name: string;
          image: string;
          ports: {
            containerPort: number;
          }[];
          env: {
            name: string;
            value: string;
          }[];
        }[];
      };
    };
  };
}

export function useGetReleaseManifest({
  namespace,
  chartName,
  options,
  context,
}: {
  namespace: string;
  chartName: string;
  context?: string;
  options?: UseQueryOptions<string>;
}) {
  const cluster = context || apiService.currentCluster;
  return useQuery<string>({
    queryKey: ["manifest", cluster, namespace, chartName],
    queryFn: () =>
      apiService.fetchWithDefaults<string>(
        `/api/helm/releases/${namespace}/${chartName}/manifests`
      ),
    ...(options ?? {}),
  });
}

export interface ContainerImage {
  resource: string;
  kind: string;
  container: string;
  image: string;
}

export function useGetImages(ns: string, name: string, context?: string) {
  const cluster = context || apiService.currentCluster;
  return useQuery<ContainerImage[]>({
    queryKey: ["images", cluster, ns, name],
    queryFn: () =>
      apiService.fetchWithSafeDefaults<ContainerImage[]>({
        url: `/api/helm/releases/${ns}/${name}/images`,
        fallback: [],
      }),
  });
}

export interface RelationNode {
  id: string;
  kind: string;
  name: string;
  inRelease: boolean;
}

export interface RelationEdge {
  source: string;
  target: string;
  type: string;
}

export interface RelationGraph {
  nodes: RelationNode[];
  edges: RelationEdge[];
}

export function useGetRelations(ns: string, name: string, context?: string) {
  const cluster = context || apiService.currentCluster;
  return useQuery<RelationGraph>({
    queryKey: ["relations", cluster, ns, name],
    queryFn: () =>
      apiService.fetchWithSafeDefaults<RelationGraph>({
        url: `/api/helm/releases/${ns}/${name}/relations`,
        fallback: { nodes: [], edges: [] },
      }),
  });
}

// List of installed k8s resources for this release
export function useGetResources(
  ns: string,
  name: string,
  enabled?: boolean,
  context?: string
) {
  const cluster = context || apiService.currentCluster;
  return useQuery<StructuredResources[]>({
    queryKey: ["resources", cluster, ns, name],
    queryFn: () =>
      apiService.fetchWithSafeDefaults<StructuredResources[]>({
        url: `/api/helm/releases/${ns}/${name}/resources?health=true`,
        fallback: [],
      }),
    select: (data) =>
      data
        ?.map((resource) => ({
          ...resource,
          status: {
            ...resource.status,
            conditions: resource.status.conditions.filter(
              (c) => c.type === HD_RESOURCE_CONDITION_TYPE
            ),
          },
        }))
        .sort((a, b) => {
          const interestingResources = [
            "STATEFULSET",
            "DEAMONSET",
            "DEPLOYMENT",
          ];
          return (
            interestingResources.indexOf(b.kind.toUpperCase()) -
            interestingResources.indexOf(a.kind.toUpperCase())
          );
        }),
    enabled,
  });
}

export function useGetResourceDescription(
  type: string,
  ns: string,
  name: string,
  apiVersion?: string,
  options?: UseQueryOptions<string>,
  context?: string
) {
  const cluster = context || apiService.currentCluster;
  const params = new URLSearchParams({ name, namespace: ns });
  if (apiVersion) {
    params.set("apiVersion", apiVersion);
  }
  return useQuery<string>({
    queryKey: ["describe", cluster, type, ns, name, apiVersion],
    queryFn: () =>
      apiService.fetchWithDefaults<string>(
        `/api/k8s/${type}/describe?${params.toString()}`,
        {
          headers: { "Content-Type": "text/plain; charset=utf-8" },
        }
      ),
    ...(options ?? {}),
  });
}
export function useGetLatestVersion(
  chartName: string,
  chartDescription?: string,
  options?: Omit<UseQueryOptions<ChartVersion[]>, "queryKey">
) {
  const params = new URLSearchParams({ name: chartName });
  if (chartDescription) {
    params.set("chart_description", chartDescription);
  }
  return useQuery<ChartVersion[]>({
    queryKey: ["latestver", chartName, chartDescription],
    queryFn: () =>
      apiService.fetchWithSafeDefaults<ChartVersion[]>({
        url: `/api/helm/repositories/latestver?${params.toString()}`,
        fallback: [],
      }),
    gcTime: 0,
    ...(options ?? {}),
  });
}
export function useGetVersions(
  chartName: string,
  options?: UseQueryOptions<LatestChartVersion[]>
) {
  return useQuery<LatestChartVersion[]>({
    queryKey: ["versions", chartName],
    queryFn: async () => {
      const url = `/api/helm/repositories/versions?name=${chartName}`;
      return await apiService.fetchWithSafeDefaults<LatestChartVersion[]>({
        url,
        fallback: [],
      });
    },
    select: (data) =>
      data?.sort((a, b) => (isNewerVersion(a.version, b.version) ? 1 : -1)),
    ...(options ?? {}),
  });
}

export function useGetReleaseInfoByType(
  params: ReleaseInfoParams,
  additionalParams = "",
  options?: UseQueryOptions<string>
) {
  const { chart, namespace, tab, revision, context } = params;
  const cluster = context || apiService.currentCluster;
  return useQuery<string>({
    queryKey: [tab, cluster, namespace, chart, revision, additionalParams],
    queryFn: () =>
      apiService.fetchWithDefaults<string>(
        `/api/helm/releases/${namespace}/${chart}/${tab}?revision=${revision}${additionalParams}`,
        {
          headers: { "Content-Type": "text/plain; charset=utf-8" },
        }
      ),
    ...(options ?? {}),
  });
}

export function useGetDiff(
  formData: FormData,
  options?: UseQueryOptions<string>
) {
  return useQuery<string>({
    queryKey: ["diff", formData],
    queryFn: () => {
      return apiService.fetchWithDefaults<string>("/diff", {
        body: formData,

        method: "POST",
      });
    },
    ...(options ?? {}),
  });
}

// Rollback the release to a previous revision
export function useRollbackRelease(
  options?: UseMutationOptions<
    string,
    Error,
    { ns: string; name: string; revision: number }
  >
) {
  return useMutation<
    string,
    Error,
    { ns: string; name: string; revision: number }
  >({
    mutationFn: ({ ns, name, revision }) => {
      const formData = new FormData();
      formData.append("revision", revision.toString());

      return apiService.fetchWithDefaults<string>(
        `/api/helm/releases/${ns}/${name}/rollback`,
        {
          method: "POST",
          body: formData,
        }
      );
    },
    ...(options ?? {}),
  });
}

// Run the tests on a release
export function useTestRelease(
  options?: UseMutationOptions<string, Error, { ns: string; name: string }>
) {
  return useMutation<string, Error, { ns: string; name: string }>({
    mutationFn: ({ ns, name }) => {
      return apiService.fetchWithDefaults<string>(
        `/api/helm/releases/${ns}/${name}/test`,
        {
          method: "POST",
        }
      );
    },
    ...(options ?? {}),
  });
}

export function useChartReleaseValues({
  namespace = "default",
  release,
  userDefinedValue,
  revision,
  options,
  version,
  context,
}: {
  namespace?: string;
  release: string;
  userDefinedValue?: string;
  revision?: number;
  version?: string;
  context?: string;
  options?: UseQueryOptions<string>;
}) {
  const cluster = context || apiService.currentCluster;
  return useQuery<string>({
    queryKey: [
      "values",
      cluster,
      namespace,
      release,
      userDefinedValue,
      version,
      revision,
    ],
    queryFn: () =>
      apiService.fetchWithDefaults(
        `/api/helm/releases/${namespace}/${release}/values?${"userDefined=true"}${
          revision ? `&revision=${revision}` : ""
        }`,
        {
          headers: { "Content-Type": "text/plain; charset=utf-8" },
        }
      ),
    ...(options ?? {}),
  });
}

export type VersionData = {
  version: string;
  repository?: string;
  urls: string[];
};

export const useVersionData = ({
  version,
  userValues,
  chartAddress,
  releaseValues,
  namespace,
  releaseName,
  isInstallRepoChart = false,
  enabled = true,
  context,
}: {
  version: string;
  userValues: string;
  chartAddress: string;
  releaseValues: string;
  namespace: string;
  releaseName: string;
  isInstallRepoChart?: boolean;
  enabled?: boolean;
  context?: string;
}) => {
  const cluster = context || apiService.currentCluster;
  return useQuery<{ [key: string]: string }>({
    queryKey: [
      cluster,
      version,
      userValues,
      chartAddress,
      releaseValues,
      namespace,
      releaseName,
      isInstallRepoChart,
    ],
    queryFn: async () => {
      const formData = getVersionManifestFormData({
        version,
        userValues,
        chart: chartAddress,
        releaseValues,
        releaseName,
      });

      const url = isInstallRepoChart
        ? `/api/helm/releases/${namespace || "default"}`
        : `/api/helm/releases/${
            namespace ? namespace : "[empty]"
          }${`/${releaseName}`}`;

      return await apiService.fetchWithSafeDefaults<{
        [key: string]: string;
      }>({
        url,
        options: {
          method: "post",
          body: formData,
        },
        fallback: {},
      });
    },

    enabled,
  });
};

// Request objects
interface ReleaseInfoParams {
  chart?: string;
  tab: string;
  namespace?: string;
  revision?: string;
  context?: string;
}

export interface StructuredResources {
  kind: string;
  apiVersion: string;
  metadata: Metadata;
  spec: Spec;
  status: Status;
}

export interface Metadata {
  name: string;
  namespace: string;
  creationTimestamp: Date;
  labels: string[];
}

export interface Spec {
  [key: string]: string;
}

export interface Status {
  conditions: Condition[];
}

export interface Condition {
  type: string;
  status: string;
  lastProbeTime: Date;
  lastTransitionTime: Date;
  reason: string;
  message: string;
}
