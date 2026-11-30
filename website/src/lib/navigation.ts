import packageJson from "../../package.json" with { type: "json" };

export const repoUrl: string = packageJson.repository;

export interface NavItem {
  slug: string;
  title: string;
}

export interface NavGroup {
  label: string;
  items: NavItem[];
}

const allPages: NavItem[] = [];

export function getPrevNext(slug: string): { prev: NavItem | null; next: NavItem | null } {
  if (!allPages.length) {
    for (const { items } of sidebarGroups) {
      allPages.push(...items);
    }
  }

  const index = allPages.findIndex((item) => item.slug === slug);

  return {
    prev: index > 0 ? allPages[index - 1] : null,
    next: index >= 0 && index < allPages.length - 1 ? allPages[index + 1] : null,
  };
}

export const sidebarGroups: NavGroup[] = [
  {
    label: "Start here",
    items: [{ slug: "getting-started", title: "Getting started" }],
  },
  {
    label: "Reference",
    items: [
      { slug: "reference/configuration", title: "Configuration" },
      { slug: "reference/hook-files", title: "Hook files" },
      { slug: "reference/hook-contract", title: "Hook contract" },
      { slug: "reference/commands", title: "rebootctl" },
      { slug: "reference/metrics", title: "Metrics" },
      { slug: "reference/alert-rules", title: "Alert rules" },
      { slug: "reference/files-and-paths", title: "Files and paths" },
    ],
  },
  {
    label: "Packages",
    items: [
      { slug: "reference/packages/overview", title: "Overview" },
      { slug: "reference/packages/puppet", title: "puppet" },
      { slug: "reference/packages/docker", title: "docker" },
      { slug: "reference/packages/prometheus", title: "prometheus" },
      { slug: "reference/packages/logged-in-users", title: "logged-in-users" },
      { slug: "reference/packages/dpkg", title: "dpkg" },
      { slug: "reference/packages/storage", title: "storage" },
      { slug: "reference/packages/alertmanager-silence", title: "alertmanager-silence" },
      { slug: "reference/packages/rabbitmq", title: "rabbitmq" },
      { slug: "reference/packages/elasticsearch", title: "elasticsearch" },
    ],
  },
];
