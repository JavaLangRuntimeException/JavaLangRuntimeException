import { withEnvTitle } from "@/shared/config/site";
import { PageContainer, PageHeader, Section } from "@/shared/ui/layout";
import { blogScene, cloudDataScene, cloudScene, deliveryScene, FlowScene, observabilityScene, requestScene, serviceScene, stackGroups, StackList } from "@/widgets/architecture";
import { SectionToc } from "@/widgets/section-toc";

const SECTIONS = [
  { id: "request", label: "Request", scene: requestScene },
  { id: "service", label: "Service", scene: serviceScene },
  { id: "delivery", label: "Delivery", scene: deliveryScene },
  { id: "observability", label: "Observability", scene: observabilityScene },
  { id: "cloud", label: "taramanji cloud", scene: cloudScene },
  { id: "cloud-data", label: "taramanji cloud · IAM & data", scene: cloudDataScene },
  { id: "blog", label: "Blog", scene: blogScene },
] as const;

// このサイト（taramanji.com）のサーバーの構成。文章を置かず、図とパケットの動きと名前だけで見せる
export default function ArchitecturePage() {
  return (
    <PageContainer width="wide">
      <title>{withEnvTitle("Architecture | taramanji.com")}</title>
      <meta
        name="description"
        content="taramanji.com architecture: Cloudflare Tunnel, Envoy Gateway, Go microservices (Connect / gRPC), Redis, Datadog, Argo CD / Argo Rollouts on kind, taramanji cloud."
      />
      <link rel="canonical" href="https://taramanji.com/architecture" />
      <PageHeader eyebrow="taramanji.com" title="Architecture" />
      <SectionToc items={[...SECTIONS.map(({ id, label }) => ({ id, label })), { id: "stack", label: "Stack" }]} />
      {SECTIONS.map(({ id, label, scene }) => (
        <Section key={id} id={id} title={label}>
          <FlowScene scene={scene} label={label} />
        </Section>
      ))}
      <Section id="stack" title="Stack">
        <StackList groups={stackGroups} />
      </Section>
    </PageContainer>
  );
}
