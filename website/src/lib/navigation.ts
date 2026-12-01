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
    label: "Guides",
    items: [
      { slug: "guides/install-and-upgrade", title: "Install and upgrade" },
      { slug: "guides/choose-maintenance-windows", title: "Choose maintenance windows" },
      { slug: "guides/write-a-hook", title: "Write a hook" },
      { slug: "guides/coordinate-a-fleet", title: "Coordinate a fleet" },
      { slug: "guides/monitor", title: "Monitor" },
      { slug: "guides/pause-and-recover", title: "Pause and recover" },
      {
        slug: "guides/replace-unattended-upgrades-reboot",
        title: "Replace unattended-upgrades' reboot",
      },
      { slug: "guides/move-from-kured", title: "Move from kured or a script" },
      { slug: "guides/troubleshoot", title: "Troubleshoot" },
    ],
  },
  {
    label: "Cookbook",
    items: [
      { slug: "cookbook/wait-for-a-backup", title: "Wait for a backup" },
      { slug: "cookbook/nobody-logged-in", title: "Nobody logged in" },
      { slug: "cookbook/stop-a-database", title: "Stop a database cleanly" },
      { slug: "cookbook/check-a-service-after-boot", title: "Check a service after boot" },
      { slug: "cookbook/silence-alerts", title: "Silence alerts" },
      { slug: "cookbook/one-host-per-cluster", title: "One host per cluster" },
      { slug: "cookbook/swarm-worker", title: "Docker Swarm worker" },
      { slug: "cookbook/elasticsearch", title: "Elasticsearch node" },
      { slug: "cookbook/rabbitmq", title: "RabbitMQ node" },
      { slug: "cookbook/nomad-client", title: "Nomad client" },
      { slug: "cookbook/consul-agent", title: "Consul agent" },
      { slug: "cookbook/ceph-osd-host", title: "Ceph OSD host" },
      { slug: "cookbook/pacemaker-node", title: "Pacemaker node" },
      { slug: "cookbook/patroni-member", title: "Patroni member" },
      { slug: "cookbook/etcd-member", title: "etcd member" },
      { slug: "cookbook/kafka-broker", title: "Kafka broker" },
      { slug: "cookbook/faq", title: "FAQ" },
    ],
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
  {
    label: "Explanation",
    items: [
      { slug: "explanation/how-a-run-works", title: "How a run works" },
      { slug: "explanation/drains-and-restores", title: "Drains and restores" },
      { slug: "explanation/fleet-lock", title: "The fleet lock" },
      { slug: "explanation/compared-with", title: "Compared with other tools" },
      { slug: "explanation/security-model", title: "Security model" },
    ],
  },
];
