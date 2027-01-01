import { Navigate, createBrowserRouter } from "react-router";
import { AppShell } from "@/components/AppShell";
import { CapacityPage } from "@/pages/CapacityPage";
import { ApisPage } from "@/pages/ApisPage";
import { CdnPage } from "@/pages/CdnPage";
import { DatabasesPage } from "@/pages/DatabasesPage";
import { SecretsPage } from "@/pages/SecretsPage";
import { DomainsPage } from "@/pages/DomainsPage";
import { QueuesPage } from "@/pages/QueuesPage";
import { RolesPage } from "@/pages/RolesPage";
import { TablesPage } from "@/pages/TablesPage";
import { FunctionsPage } from "@/pages/FunctionsPage";
import { LogsPage } from "@/pages/LogsPage";
import { MetricsPage } from "@/pages/MetricsPage";
import { NotFoundPage } from "@/pages/NotFoundPage";
import { OverviewPage } from "@/pages/OverviewPage";
import { SchedulesPage } from "@/pages/SchedulesPage";
import { StoragePage } from "@/pages/StoragePage";
import { StreamsPage } from "@/pages/StreamsPage";
import { UserPoolsPage } from "@/pages/UserPoolsPage";
import { WebAppsPage } from "@/pages/WebAppsPage";

const guide = async () => ({ Component: (await import("@/pages/GuidePage")).GuidePage });

export const router = createBrowserRouter([
  {
    element: <AppShell />,
    children: [
      { index: true, element: <OverviewPage /> },
      { path: "capacity", element: <CapacityPage /> },
      { path: "metrics", element: <MetricsPage /> },
      { path: "storage", element: <StoragePage /> },
      { path: "functions", element: <FunctionsPage /> },
      { path: "apis", element: <ApisPage /> },
      { path: "cdn", element: <CdnPage /> },
      { path: "webapps", element: <WebAppsPage /> },
      { path: "domains", element: <DomainsPage /> },
      { path: "queues", element: <QueuesPage /> },
      { path: "rds", element: <DatabasesPage key="postgres" engine="postgres" /> },
      { path: "elasticache", element: <DatabasesPage key="redis" engine="redis" /> },
      // 前の URL（ブックマークのため）
      { path: "databases", element: <Navigate to="/rds" replace /> },
      { path: "dynamodb", element: <TablesPage /> },
      { path: "roles", element: <RolesPage /> },
      { path: "logs", element: <LogsPage /> },
      { path: "firehose", element: <StreamsPage /> },
      { path: "scheduler", element: <SchedulesPage /> },
      { path: "cognito", element: <UserPoolsPage /> },
      { path: "secrets", element: <SecretsPage /> },
      // ガイドは文章と絵が多いので、開いたときに読み込む
      { path: "guide", lazy: guide },
      { path: "guide/:slug", lazy: guide },
      { path: "*", element: <NotFoundPage /> },
    ],
  },
]);
