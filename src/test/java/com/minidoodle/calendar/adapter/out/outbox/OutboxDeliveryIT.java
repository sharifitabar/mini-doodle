package com.minidoodle.calendar.adapter.out.outbox;

import com.minidoodle.calendar.application.port.out.EventOutbox;
import com.minidoodle.calendar.application.port.out.EventPublisher;
import com.minidoodle.calendar.domain.event.CalendarEvent;
import com.minidoodle.calendar.domain.event.SlotCreated;
import com.minidoodle.calendar.domain.event.SlotUpdated;
import com.minidoodle.jooq.tables.Calendars;
import com.minidoodle.jooq.tables.OutboxEvents;
import com.minidoodle.jooq.tables.Users;
import com.minidoodle.jooq.tables.records.OutboxEventsRecord;

import java.nio.file.Files;
import java.nio.file.Path;
import java.time.OffsetDateTime;
import java.time.ZoneOffset;
import java.util.ArrayList;
import java.util.List;
import java.util.UUID;
import java.util.concurrent.atomic.AtomicBoolean;

import org.jooq.DSLContext;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.boot.test.context.TestConfiguration;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Import;
import org.springframework.context.annotation.Primary;
import org.springframework.test.context.ActiveProfiles;

import io.micrometer.core.instrument.MeterRegistry;

import static org.assertj.core.api.Assertions.assertThat;

/**
 * Delivery runs outside the write transaction, so this test does not extend {@code
 * PostgresIntegrationTest}. It commits its rows and removes them after each test.
 *
 * <p>The publisher is replaceable, so a failed delivery is a real code path and not a special
 * production branch.
 */
@SpringBootTest
@ActiveProfiles("test")
@Import(OutboxDeliveryIT.FailingPublisherConfig.class)
class OutboxDeliveryIT {

    private static final AtomicBoolean FAIL = new AtomicBoolean();
    private static UUID failingEvent;
    private static final List<UUID> DELIVERED = new ArrayList<>();

    @TestConfiguration
    static class FailingPublisherConfig {

        @Bean
        @Primary
        EventPublisher testPublisher() {
            LoggingEventPublisher logging = new LoggingEventPublisher();
            return message -> {
                if (FAIL.get() || message.eventId().equals(failingEvent)) {
                    throw new IllegalStateException("publisher is not available");
                }
                DELIVERED.add(message.eventId());
                logging.publish(message);
            };
        }
    }

    @Autowired private EventOutbox outbox;
    @Autowired private OutboxRelay relay;
    @Autowired private DSLContext dsl;
    @Autowired private MeterRegistry registry;

    private UUID userId;
    private UUID calendarId;

    @BeforeEach
    void seedCalendar() {
        userId = UUID.randomUUID();
        calendarId = UUID.randomUUID();
        dsl.insertInto(Users.USERS)
                .columns(Users.USERS.ID, Users.USERS.DISPLAY_NAME)
                .values(userId, "Outbox Delivery User")
                .execute();
        dsl.insertInto(Calendars.CALENDARS)
                .columns(Calendars.CALENDARS.ID, Calendars.CALENDARS.USER_ID)
                .values(calendarId, userId)
                .execute();
        DELIVERED.clear();
        FAIL.set(false);
        failingEvent = null;
    }

    @AfterEach
    void cleanUp() {
        dsl.deleteFrom(OutboxEvents.OUTBOX_EVENTS)
                .where(OutboxEvents.OUTBOX_EVENTS.CALENDAR_ID.eq(calendarId))
                .execute();
        dsl.deleteFrom(Users.USERS).where(Users.USERS.ID.eq(userId)).execute();
        FAIL.set(false);
        failingEvent = null;
    }

    private UUID appendSlotCreated() {
        return appendSlotCreated(UUID.randomUUID());
    }

    private UUID appendSlotCreated(UUID slotId) {
        OffsetDateTime now = OffsetDateTime.now(ZoneOffset.UTC);
        CalendarEvent event =
                new SlotCreated(
                        UUID.randomUUID(), calendarId, slotId, now.plusDays(1), 30, "FREE", now);
        outbox.append(List.of(event));
        return event.eventId();
    }

    private UUID appendSlotUpdated(UUID slotId) {
        OffsetDateTime now = OffsetDateTime.now(ZoneOffset.UTC);
        CalendarEvent event =
                new SlotUpdated(
                        UUID.randomUUID(),
                        calendarId,
                        slotId,
                        now.plusDays(1),
                        60,
                        "FREE",
                        List.of("durationMinutes"),
                        now);
        outbox.append(List.of(event));
        return event.eventId();
    }

    private OutboxEventsRecord row(UUID eventId) {
        return dsl.selectFrom(OutboxEvents.OUTBOX_EVENTS)
                .where(OutboxEvents.OUTBOX_EVENTS.EVENT_ID.eq(eventId))
                .fetchOne();
    }

    private long pendingRows() {
        return dsl.fetchCount(
                dsl.selectFrom(OutboxEvents.OUTBOX_EVENTS)
                        .where(OutboxEvents.OUTBOX_EVENTS.CALENDAR_ID.eq(calendarId))
                        .and(OutboxEvents.OUTBOX_EVENTS.STATE.eq("PENDING")));
    }

    @Test
    void failedEventBlocksItsSlotWhileAnotherSlotProceeds() {
        UUID slotId = UUID.randomUUID();
        UUID first = appendSlotCreated(slotId);
        UUID second = appendSlotUpdated(slotId);
        UUID unrelated = appendSlotCreated();
        failingEvent = first;
        double failedBefore = registry.get("minidoodle.outbox.failed").counter().count();

        relay.runPoll();

        assertThat(registry.get("minidoodle.outbox.pending").gauge().value()).isEqualTo(2);
        assertThat(registry.get("minidoodle.outbox.failed").counter().count())
                .isEqualTo(failedBefore + 1);
        assertThat(DELIVERED).containsExactly(unrelated);
        assertThat(row(first).getAttempts()).isEqualTo(1);
        assertThat(row(second).getState()).isEqualTo("PENDING");
        assertThat(row(second).getAttempts()).isZero();
    }

    @Test
    void failedHeadBlocksItsSuccessorUntilRecoveryPreservesTheOriginalEvent() throws Exception {
        UUID slotId = UUID.randomUUID();
        UUID first = appendSlotCreated(slotId);
        UUID second = appendSlotUpdated(slotId);
        OutboxEventsRecord original = row(first);
        failingEvent = first;
        for (int attempt = 0; attempt < 5; attempt++) {
            relay.pollOnce();
        }
        assertThat(row(first).getState()).isEqualTo("FAILED");
        UUID unrelated = appendSlotCreated();
        relay.pollOnce();
        assertThat(DELIVERED).containsExactly(unrelated);
        assertThat(row(second).getAttempts()).isZero();

        recover(first);

        OutboxEventsRecord recovered = row(first);
        assertThat(recovered.getId()).isEqualTo(original.getId());
        assertThat(recovered.getEventId()).isEqualTo(original.getEventId());
        assertThat(recovered.getPayload()).isEqualTo(original.getPayload());
        assertThat(recovered.getEventType()).isEqualTo(original.getEventType());
        assertThat(recovered.getSchemaVersion()).isEqualTo(original.getSchemaVersion());
        assertThat(recovered.getAggregateType()).isEqualTo(original.getAggregateType());
        assertThat(recovered.getAggregateId()).isEqualTo(original.getAggregateId());
        assertThat(recovered.getCalendarId()).isEqualTo(original.getCalendarId());
        assertThat(recovered.getOccurredAt()).isEqualTo(original.getOccurredAt());
        assertThat(recovered.getCreatedAt()).isEqualTo(original.getCreatedAt());
        assertThat(recovered.getAttempts()).isZero();
        assertThat(recovered.getLastError()).isNull();
        assertThat(recovered.getFailedAt()).isNull();
        assertThat(recovered.getPublishedAt()).isNull();
        failingEvent = null;
        relay.pollOnce();
        assertThat(DELIVERED).containsExactly(unrelated, first);
        relay.pollOnce();
        assertThat(DELIVERED).containsExactly(unrelated, first, second);
        recover(second);
        assertThat(row(second).getState()).isEqualTo("PUBLISHED");
        String diagnostics = Files.readString(Path.of("ops/outbox/diagnostics.sql"));
        dsl.connection(
                connection -> {
                    try (var statement = connection.createStatement()) {
                        statement.execute(diagnostics);
                    }
                });
    }

    private void recover(UUID eventId) throws Exception {
        String sql = Files.readString(Path.of("ops/outbox/recover.sql"));
        dsl.connection(
                connection -> {
                    try (var statement = connection.createStatement()) {
                        statement.execute("SET app.outbox_recovery_event_id = '" + eventId + "'");
                        statement.execute(sql);
                    }
                });
    }

    @Test
    void blockedRowsDoNotConsumeTheBatchLimit() {
        UUID slotId = UUID.randomUUID();
        UUID first = appendSlotCreated(slotId);
        for (int index = 0; index < 60; index++) {
            appendSlotUpdated(slotId);
        }
        UUID unrelated = appendSlotCreated();
        failingEvent = first;

        relay.pollOnce();

        assertThat(DELIVERED).containsExactly(unrelated);
        assertThat(pendingRows()).isEqualTo(61);
    }

    @Test
    void recoveryStartsANewAttemptCycleAndIgnoresOtherStates() throws Exception {
        UUID first = appendSlotCreated();
        failingEvent = first;
        for (int attempt = 0; attempt < 5; attempt++) {
            relay.pollOnce();
        }
        double failedBefore = registry.get("minidoodle.outbox.failed").counter().count();
        recover(first);
        recover(UUID.randomUUID());
        for (int attempt = 0; attempt < 4; attempt++) {
            relay.pollOnce();
        }
        assertThat(row(first).getState()).isEqualTo("PENDING");
        assertThat(row(first).getAttempts()).isEqualTo(4);
        recover(first);
        assertThat(row(first).getAttempts()).isEqualTo(4);
        relay.pollOnce();
        assertThat(row(first).getState()).isEqualTo("FAILED");
        assertThat(row(first).getAttempts()).isEqualTo(5);
        assertThat(registry.get("minidoodle.outbox.failed").counter().count())
                .isEqualTo(failedBefore + 5);
    }

    @Test
    void successfulEventsOfOneSlotNeedSeparatePollsAndRemainVisibleInTheGauge() {
        UUID slotId = UUID.randomUUID();
        UUID first = appendSlotCreated(slotId);
        UUID second = appendSlotUpdated(slotId);
        double publishedBefore = registry.get("minidoodle.outbox.published").counter().count();
        double failedBefore = registry.get("minidoodle.outbox.failed").counter().count();

        relay.runPoll();

        assertThat(DELIVERED).containsExactly(first);
        assertThat(row(second).getState()).isEqualTo("PENDING");
        assertThat(registry.get("minidoodle.outbox.pending").gauge().value()).isEqualTo(1);
        relay.runPoll();
        assertThat(DELIVERED).containsExactly(first, second);
        assertThat(registry.get("minidoodle.outbox.pending").gauge().value()).isZero();
        assertThat(registry.get("minidoodle.outbox.published").counter().count())
                .isEqualTo(publishedBefore + 2);
        assertThat(registry.get("minidoodle.outbox.failed").counter().count())
                .isEqualTo(failedBefore);
    }

    @Test
    void pollDeliversPendingRowsInCaptureOrder() {
        UUID first = appendSlotCreated();
        UUID second = appendSlotCreated();

        relay.pollOnce();

        assertThat(row(first).getState()).isEqualTo("PUBLISHED");
        assertThat(row(first).getPublishedAt()).isNotNull();
        assertThat(row(second).getState()).isEqualTo("PUBLISHED");
        assertThat(DELIVERED).containsExactly(first, second);
    }

    @Test
    void aFailedDeliveryIncrementsTheAttemptAndKeepsTheRowPending() {
        UUID eventId = appendSlotCreated();
        FAIL.set(true);

        relay.pollOnce();

        OutboxEventsRecord row = row(eventId);
        assertThat(row.getState()).isEqualTo("PENDING");
        assertThat(row.getAttempts()).isEqualTo(1);
        assertThat(row.getLastError()).contains("publisher is not available");
        assertThat(DELIVERED).isEmpty();
    }

    @Test
    void fiveFailuresSetTheFailedStateAndStopTheAttempts() {
        UUID eventId = appendSlotCreated();
        FAIL.set(true);

        for (int attempt = 0; attempt < 5; attempt++) {
            relay.pollOnce();
        }

        OutboxEventsRecord row = row(eventId);
        assertThat(row.getState()).isEqualTo("FAILED");
        assertThat(row.getAttempts()).isEqualTo(5);
        assertThat(row.getFailedAt()).isNotNull();

        relay.pollOnce();

        assertThat(row(eventId).getAttempts()).isEqualTo(5);
    }

    @Test
    void runPollUpdatesThePendingGaugeAndTheCounters() {
        appendSlotCreated();
        appendSlotCreated();
        double publishedBefore = registry.get("minidoodle.outbox.published").counter().count();

        relay.runPoll();

        assertThat(pendingRows()).isZero();
        assertThat(registry.get("minidoodle.outbox.pending").gauge().value()).isZero();
        assertThat(registry.get("minidoodle.outbox.published").counter().count())
                .isEqualTo(publishedBefore + 2);
    }

    @Test
    void runPollCountsAFailedDeliveryAndShowsThePendingRow() {
        appendSlotCreated();
        double failedBefore = registry.get("minidoodle.outbox.failed").counter().count();
        FAIL.set(true);

        relay.runPoll();

        assertThat(pendingRows()).isEqualTo(1);
        assertThat(registry.get("minidoodle.outbox.pending").gauge().value()).isEqualTo(1);
        assertThat(registry.get("minidoodle.outbox.failed").counter().count())
                .isEqualTo(failedBefore + 1);
    }
}
