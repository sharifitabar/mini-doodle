package com.minidoodle.architecture.fixture.shared;

import com.minidoodle.jooq.tables.Users;

/**
 * Deliberately violates "only outbound adapters use jOOQ" by reaching from a shared component into
 * a generated table.
 */
public class SharedReachingForGeneratedTables {

    public Object reachOut() {
        return Users.USERS;
    }
}
