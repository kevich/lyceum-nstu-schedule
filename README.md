## Lyceum NSTU Schedule

[![Go build status](https://github.com/kevich/lyceum-nstu-schedule/actions/workflows/go.yml/badge.svg?branch=main)](https://github.com/kevich/lyceum-nstu-schedule/actions/workflows/go.yml)
[![Coverage Status](https://coveralls.io/repos/github/kevich/lyceum-nstu-schedule/badge.svg?branch=main)](https://coveralls.io/github/kevich/lyceum-nstu-schedule?branch=main)

A Go application that scrapes and transforms NSTU Lyceum schedule data into a structured format suitable for Yandex.Alice skill integration.

### Features
- Converts NIKA JSON to human-readable schedule structures
- Handles date ranges, replacements, and cancellations
- Minimal dependencies; pure transformation logic
- Ready for Yandex.Alice voice assistant integration

### Development
Prerequisites: Go 1.23+

### Monitoring
Requests the skill could not answer are logged as JSON lines to stdout, which Yandex Cloud Functions
sends to Cloud Logging (the `level` and `msg` fields become the entry's level and message, the rest its JSON payload).
Each entry carries a `request` group with the session id, message id, command, original utterance,
NLU tokens, entities and `class_and_date` slots, so the request can be turned into a test fixture.

| Level | `msg` | When |
|-------|-------|------|
| ERROR | `schedule request failed` | the lyceum site could not be read or parsed (`error` says why) |
| ERROR | `request panicked` | a bug crashed the handler (`panic`, `stack`); the user gets a generic reply |
| WARN  | `request not understood` | no class or no date was recognized (`reason`) |
| WARN  | `class not in schedule` | the class is not on the site (`known_classes` lists those that are) |
| WARN  | `date not in schedule` | the site has no schedule for that date yet |

To review failures, filter the function's log group by level `WARN` or higher.
