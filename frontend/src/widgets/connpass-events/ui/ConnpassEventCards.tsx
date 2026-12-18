import { useState } from "react";
import { Button } from "@/components/base/buttons/button";
import { useConnpassEvents, usePastConnpassEvents, type ConnpassEvent } from "@/entities/event";
import { intlLocale, useLocale, useT, type Locale } from "@/shared/lib/i18n";
import { Section, Skeleton } from "@/shared/ui/layout";

const formatDate = (dateString: string, locale: Locale) =>
  new Date(dateString).toLocaleDateString(intlLocale(locale), { year: "numeric", month: "long", day: "numeric", hour: "2-digit", minute: "2-digit" });

/** connpass で主催しているイベント */
export function ConnpassEventCards() {
  const t = useT();
  const { data: events, isPending } = useConnpassEvents();

  return (
    <Section
      id="events"
      title="Organized Events"
    >
      {isPending && (
        <div className="flex flex-col gap-3" aria-busy="true">
          <p className="text-body-2-regular text-text-tertiary">{t({ ja: "イベント取得中...", en: "Loading events..." })}</p>
          <Skeleton className="h-36" />
        </div>
      )}
      {!isPending && (events ?? []).length === 0 && <p className="text-body-2-regular text-text-tertiary">{t({ ja: "直近の主催イベントはありません", en: "No upcoming events I am organizing." })}</p>}
      {!isPending && events && events.length > 0 && (
        <ul className="flex flex-col gap-3">
          {events.map((event) => (
            <li key={String(event.eventId)}>
              <EventCard event={event} />
            </li>
          ))}
        </ul>
      )}
      <PastEvents />
    </Section>
  );
}

/** 過去に主催したイベント。ボタンを押してから取りに行く */
function PastEvents() {
  const t = useT();
  const [open, setOpen] = useState(false);
  const { data: events, isPending, isError } = usePastConnpassEvents(open);
  return (
    <div className="flex flex-col gap-3">
      <div>
        <Button variant="secondary" size="small" aria-expanded={open} aria-controls="past-events" onClick={() => setOpen((v) => !v)}>
          {open ? t({ ja: "過去開催のイベントを閉じる", en: "Hide past events" }) : t({ ja: "過去開催のイベントを開く(5件)", en: "Show past events (5)" })}
        </Button>
      </div>
      {open && (
        <div id="past-events" className="flex flex-col gap-3">
          {isPending && (
            <div className="flex flex-col gap-3" aria-busy="true">
              <p className="text-body-2-regular text-text-tertiary">{t({ ja: "イベント取得中...", en: "Loading events..." })}</p>
              <Skeleton className="h-36" />
            </div>
          )}
          {isError && <p className="text-body-2-regular text-text-tertiary">{t({ ja: "過去のイベントを取得できませんでした", en: "Could not load past events." })}</p>}
          {!isPending && !isError && (events ?? []).length === 0 && <p className="text-body-2-regular text-text-tertiary">{t({ ja: "過去の主催イベントはありません", en: "No past events I organized." })}</p>}
          {events && events.length > 0 && (
            <ul className="flex flex-col gap-3">
              {events.map((event) => (
                <li key={String(event.eventId)}>
                  <EventCard event={event} />
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  );
}

function EventCard({ event }: { event: ConnpassEvent }) {
  const t = useT();
  const locale = useLocale();
  return (
    <a
      href={event.eventUrl}
      target="_blank"
      rel="noopener noreferrer"
      className="group flex flex-col overflow-hidden rounded-xl border border-border-button-default bg-background-primary-default outline-none lift focus-visible:ring-2 focus-visible:ring-border-focus-ring sm:flex-row"
    >
      {event.imageUrl && (
        <img src={event.imageUrl} alt="" loading="lazy" className="aspect-[2/1] w-full object-cover sm:aspect-auto sm:w-56" />
      )}
      <div className="flex flex-1 flex-col gap-3 p-5">
        <h3 className="line-clamp-2 text-headline-semibold text-text-primary">{event.title}</h3>
        <dl className="flex flex-col gap-1.5 text-body-2-regular text-text-secondary">
          <div className="flex items-center gap-2">
            <dt className="meta shrink-0">{t({ ja: "場所", en: "Venue" })}</dt>
            <dd className="line-clamp-1">{event.place}</dd>
          </div>
          <div className="flex items-center gap-2">
            <dt className="meta shrink-0">{t({ ja: "日時", en: "Date" })}</dt>
            <dd>{formatDate(event.startedAt, locale)}</dd>
          </div>
          <div className="flex items-center gap-2">
            <dt className="sr-only">{t({ ja: "参加者", en: "Participants" })}</dt>
            <dd>
              {t({ ja: "参加者", en: "Participants" })}: {event.accepted}/{event.limit || "∞"}
              {event.waiting > 0 && ` (${t({ ja: "補欠", en: "Waitlist" })}: ${event.waiting})`}
            </dd>
          </div>
        </dl>
        <span className="mt-auto inline-flex items-center gap-1 text-body-2-semibold text-accent-300">
          {t({ ja: "詳細を見る", en: "View details" })}
        </span>
      </div>
    </a>
  );
}
