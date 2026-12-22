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

### Deployment
Every push to `main` deploys the skill: the `deploy` job of the GitHub Actions workflow
([`.github/workflows/go.yml`](.github/workflows/go.yml)) publishes a new Yandex Cloud Functions version
once build, vet and tests pass. Pull requests and other branches are only built and tested, never deployed.
The job reads the service account key from the `YC_SA_JSON_CREDENTIALS` secret and the folder and function from the
`YC_FOLDER_ID` and `YC_FUNCTION_NAME` variables.

### Monitoring
Requests the skill could not answer are logged as JSON lines to stdout, which Yandex Cloud Functions
sends to Cloud Logging (the `level` and `msg` fields become the entry's level and message, the rest its JSON payload).
Each entry carries a `request` group with the session id, message id, command, original utterance,
NLU tokens, entities, `class_and_date` slots, time zone and `client_id`, so the request can be turned into a test fixture.
The developer console's test chat runs the draft intent grammar while real devices run the published one; it sends
`client_id` `ru.yandex.searchplugin/7.16 (none none; android 4.4.2)` and time zone `UTC`.

When the intent does not match, the class and day are looked for in the NLU tokens
(a class number followed by a letter or parallel, a date entity or a weekday).
A request without a class but with a day is checked for a teacher's surname in any grammatical case
(«расписание Борисовой на завтра»); when no form matches exactly, a surname that sounds the same is accepted, since speech
recognition spells unfamiliar surnames by ear («Цысс» as «цисс», «Кондратьевой» as «кондратьево»). The teacher's day is built from the class schedules, so it includes
replacements and cancellations. Namesakes are told apart by the first name and patronymic of a `YANDEX.FIO` entity.

| Level | `msg` | When |
|-------|-------|------|
| ERROR | `schedule request failed` | the lyceum site could not be read or parsed (`error` says why) |
| ERROR | `request panicked` | a bug crashed the handler (`panic`, `stack`); the user gets a generic reply |
| WARN  | `request not understood` | no class or teacher, or no date was recognized (`reason`) |
| WARN  | `teacher ambiguous` | several teachers fit the surname (`teachers`); the user is asked for the name and patronymic |
| WARN  | `class not in schedule` | the class is not on the site (`known_classes` lists those that are) |
| WARN  | `date not in schedule` | the site has no schedule for that date yet (`class` or `teacher`) |

To review failures, filter the function's log group by level `WARN` or higher.
