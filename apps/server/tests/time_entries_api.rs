//! Time logged on tasks (port of upstream #95): members log, edit and delete their own time,
//! `time.manage` (owners and admins) covers other members' time, nobody reaches the time of a task
//! they do not see, and a task shows its own and its live sub-issues' totals. A project takes new
//! time only while it shows the workspace's time tracking field (upstream #87).

use axum::http::StatusCode;
use serde_json::{Value, json};

use crate::task_support::{Fixture, Person};

fn id(value: &Value) -> &str {
    value["id"].as_str().unwrap()
}

async fn log(world: &Fixture, person: &Person, task: &Value, body: Value) -> (StatusCode, Value) {
    world
        .call(
            person,
            "POST",
            &format!("/tasks/{}/time-entries", id(task)),
            Some(body),
        )
        .await
}

async fn time_of(world: &Fixture, person: &Person, task: &Value) -> Value {
    world
        .ok(
            person,
            "GET",
            &format!("/tasks/{}/time-entries", id(task)),
            None,
        )
        .await
}

/// Shows the workspace's time tracking field (made on first use) in `project`, as `person` (who
/// must manage the project); returns the field's id.
async fn time_tracking(world: &Fixture, person: &Person, project: &str) -> String {
    let gallery = world.ok(person, "GET", "/task-fields", None).await;
    let existing = gallery["items"]
        .as_array()
        .unwrap()
        .iter()
        .find(|field| field["kind"] == "time_tracking")
        .map(|field| id(field).to_owned());
    let field = match existing {
        Some(field) => field,
        None => {
            let created = world
                .ok(
                    person,
                    "POST",
                    "/task-fields",
                    Some(json!({"name": "Time tracking", "kind": "time_tracking"})),
                )
                .await;
            id(&created).to_owned()
        }
    };
    world
        .ok(
            person,
            "PUT",
            &format!("/projects/{project}/fields"),
            Some(json!({"field_ids": [field]})),
        )
        .await;
    field
}

#[tokio::test]
async fn members_manage_their_own_time_and_admins_everyones() {
    let world = Fixture::new().await;
    time_tracking(&world, &world.owner, &world.project_id).await;
    let admin = world.person("admin", "admin").await;
    let ada = world.person("ada", "member").await;
    let bob = world.person("bob", "member").await;
    let task = world.task(&ada, "Parser", json!({})).await;

    let (status, own) = log(
        &world,
        &ada,
        &task,
        json!({"minutes": 90, "worked_on": "2026-11-10", "note": "Fixed it"}),
    )
    .await;
    assert_eq!(status, StatusCode::CREATED, "{own}");
    assert_eq!(own["user_id"], json!(ada.id.to_string()));
    assert_eq!(own["can_edit"], json!(true));
    // Without a day, the entry is for today.
    let (_, today) = log(&world, &ada, &task, json!({"minutes": 5})).await;
    assert_eq!(today["worked_on"].as_str().unwrap().len(), 10);

    // A member logs no time for someone else; an admin does.
    let (status, _) = log(
        &world,
        &bob,
        &task,
        json!({"minutes": 30, "user_id": ada.id.to_string()}),
    )
    .await;
    assert_eq!(status, StatusCode::FORBIDDEN);
    let (status, for_bob) = log(
        &world,
        &admin,
        &task,
        json!({"minutes": 30, "user_id": bob.id.to_string()}),
    )
    .await;
    assert_eq!(status, StatusCode::CREATED, "{for_bob}");
    assert_eq!(for_bob["created_by"], json!(admin.id.to_string()));

    // Bob sees Ada's entry but may not change or delete it, nor give his entry to Ada.
    let listed = time_of(&world, &bob, &task).await;
    let theirs = listed["items"]
        .as_array()
        .unwrap()
        .iter()
        .find(|entry| entry["id"] == own["id"])
        .unwrap();
    assert_eq!(theirs["can_edit"], json!(false));
    let entry_path = |entry: &Value| format!("/time-entries/{}", id(entry));
    let (status, _) = world
        .call(
            &bob,
            "PATCH",
            &entry_path(&own),
            Some(json!({"minutes": 1})),
        )
        .await;
    assert_eq!(status, StatusCode::FORBIDDEN);
    let (status, _) = world.call(&bob, "DELETE", &entry_path(&own), None).await;
    assert_eq!(status, StatusCode::FORBIDDEN);
    let (status, _) = world
        .call(
            &bob,
            "PATCH",
            &entry_path(&for_bob),
            Some(json!({"user_id": ada.id.to_string()})),
        )
        .await;
    assert_eq!(status, StatusCode::FORBIDDEN);

    // Bob edits the time logged for him; a stale version conflicts.
    let edited = world
        .ok(
            &bob,
            "PATCH",
            &entry_path(&for_bob),
            Some(json!({"minutes": 45, "expected_version": 0})),
        )
        .await;
    assert_eq!(
        (edited["minutes"].clone(), edited["version"].clone()),
        (json!(45), json!(1))
    );
    let (status, _) = world
        .call(
            &bob,
            "PATCH",
            &entry_path(&for_bob),
            Some(json!({"minutes": 50, "expected_version": 0})),
        )
        .await;
    assert_eq!(status, StatusCode::CONFLICT);

    // The admin changes and deletes Ada's time.
    world
        .ok(
            &admin,
            "PATCH",
            &entry_path(&own),
            Some(json!({"billable": true})),
        )
        .await;
    world.ok(&admin, "DELETE", &entry_path(&today), None).await;
    let listed = time_of(&world, &ada, &task).await;
    assert_eq!(listed["total_minutes"], json!(90 + 45));
    assert_eq!(listed["items"].as_array().unwrap().len(), 2);
    assert_eq!(listed["items"][0]["worked_on"], json!("2026-11-10"));
    assert_eq!(listed["items"][0]["billable"], json!(true));
}

#[tokio::test]
async fn entries_stay_within_their_limits() {
    let world = Fixture::new().await;
    time_tracking(&world, &world.owner, &world.project_id).await;
    let task = world.task(&world.owner, "Limits", json!({})).await;
    for (body, field) in [
        (json!({"minutes": 0}), "minutes"),
        (json!({"minutes": 1441}), "minutes"),
        (
            json!({"minutes": 30, "worked_on": "2026-02-30"}),
            "worked_on",
        ),
        (
            json!({"minutes": 30, "worked_on": "10/11/2026"}),
            "worked_on",
        ),
        (json!({"minutes": 30, "note": "x".repeat(10_001)}), "note"),
    ] {
        let (status, problem) = log(&world, &world.owner, &task, body.clone()).await;
        assert_eq!(
            status,
            StatusCode::UNPROCESSABLE_ENTITY,
            "{body}: {problem}"
        );
        assert!(problem.to_string().contains(field), "{body}: {problem}");
    }
    // A negative number is no JSON `u32`.
    let (status, _) = log(&world, &world.owner, &task, json!({"minutes": -5})).await;
    assert!(status.is_client_error());
    let (status, _) = log(
        &world,
        &world.owner,
        &task,
        json!({"minutes": 1440, "note": "x".repeat(10_000)}),
    )
    .await;
    assert_eq!(status, StatusCode::CREATED);
}

#[tokio::test]
async fn a_task_counts_the_time_of_its_live_sub_issues() {
    let world = Fixture::new().await;
    time_tracking(&world, &world.owner, &world.project_id).await;
    let owner = &world.owner;
    let parent = world.task(owner, "Parent", json!({})).await;
    let child = world
        .task(owner, "Child", json!({"parent_task_id": id(&parent)}))
        .await;
    let grandchild = world
        .task(owner, "Grandchild", json!({"parent_task_id": id(&child)}))
        .await;
    let trashed = world
        .task(owner, "Trashed", json!({"parent_task_id": id(&parent)}))
        .await;
    // A task from before the migration has no time.
    let empty = time_of(&world, owner, &parent).await;
    assert_eq!(
        (
            empty["total_minutes"].clone(),
            empty["sub_issues_minutes"].clone()
        ),
        (json!(0), json!(0))
    );

    for (task, minutes) in [
        (&parent, 10),
        (&child, 20),
        (&grandchild, 30),
        (&trashed, 40),
    ] {
        log(&world, owner, task, json!({"minutes": minutes})).await;
    }
    world
        .ok(
            owner,
            "DELETE",
            &format!(
                "/tasks/{}?expected_version={}",
                id(&trashed),
                trashed["version"]
            ),
            None,
        )
        .await;
    let time = time_of(&world, owner, &parent).await;
    assert_eq!(time["total_minutes"], json!(10));
    assert_eq!(time["sub_issues_minutes"], json!(50));
    let time = time_of(&world, owner, &child).await;
    assert_eq!(
        (
            time["total_minutes"].clone(),
            time["sub_issues_minutes"].clone()
        ),
        (json!(20), json!(30))
    );
}

#[tokio::test]
async fn nobody_reaches_the_time_of_a_task_they_do_not_see() {
    let world = Fixture::new().await;
    time_tracking(&world, &world.owner, &world.project_id).await;
    let ada = world.person("ada", "member").await;
    let bob = world.person("bob", "member").await;
    let secret = world
        .ok(
            &ada,
            "POST",
            "/projects",
            Some(json!({"name": "Secret", "key": "SEC", "color": "#336699", "private": true})),
        )
        .await;
    time_tracking(&world, &ada, id(&secret)).await;
    let status: String = sqlx::query_scalar(
        "SELECT id FROM task_statuses WHERE project_id = $1 ORDER BY position LIMIT 1",
    )
    .bind(id(&secret))
    .fetch_one(world.database.pool())
    .await
    .unwrap();
    let task = world
        .ok(
            &ada,
            "POST",
            "/tasks",
            Some(json!({"project_id": id(&secret), "status_id": status, "title": "Hidden"})),
        )
        .await;
    let (_, entry) = log(&world, &ada, &task, json!({"minutes": 15})).await;

    let missing = world
        .call(
            &bob,
            "GET",
            &format!("/tasks/{}/time-entries", id(&task)),
            None,
        )
        .await;
    for (method, path, body) in [
        (
            "POST",
            format!("/tasks/{}/time-entries", id(&task)),
            Some(json!({"minutes": 5})),
        ),
        (
            "PATCH",
            format!("/time-entries/{}", id(&entry)),
            Some(json!({"minutes": 5})),
        ),
        ("DELETE", format!("/time-entries/{}", id(&entry)), None),
    ] {
        let (code, answer) = world.call(&bob, method, &path, body).await;
        assert_eq!(
            (code, answer["code"].clone()),
            (missing.0, missing.1["code"].clone()),
            "{method} {path}"
        );
    }
    assert_eq!(missing.0, StatusCode::NOT_FOUND);

    // The owner sees the project, but may not log time for a member who does not.
    let (code, problem) = log(
        &world,
        &world.owner,
        &task,
        json!({"minutes": 5, "user_id": bob.id.to_string()}),
    )
    .await;
    assert_eq!(code, StatusCode::UNPROCESSABLE_ENTITY, "{problem}");
    // A guest is nobody who works on tasks.
    let guest = world.person("gus", "guest").await;
    let general = world.task(&world.owner, "Open", json!({})).await;
    let (code, _) = log(
        &world,
        &world.owner,
        &general,
        json!({"minutes": 5, "user_id": guest.id.to_string()}),
    )
    .await;
    assert_eq!(code, StatusCode::UNPROCESSABLE_ENTITY);
}

#[tokio::test]
async fn spend_logs_time_with_its_comment() {
    let world = Fixture::new().await;
    time_tracking(&world, &world.owner, &world.project_id).await;
    let ada = world.person("ada", "member").await;
    let task = world.task(&ada, "Review", json!({})).await;
    let comment = world
        .ok(
            &ada,
            "POST",
            &format!("/tasks/{}/comments", id(&task)),
            Some(json!({"body": "Paired on the review", "time": {"minutes": 75, "worked_on": "2026-11-20"}})),
        )
        .await;
    let time = time_of(&world, &ada, &task).await;
    let entry = &time["items"][0];
    assert_eq!(entry["comment_id"], comment["id"]);
    assert_eq!(
        (entry["minutes"].clone(), entry["note"].clone()),
        (json!(75), json!("Paired on the review"))
    );
    assert_eq!(entry["user_id"], json!(ada.id.to_string()));

    // Bad time refuses the comment too: both are one write.
    let (code, _) = world
        .call(
            &ada,
            "POST",
            &format!("/tasks/{}/comments", id(&task)),
            Some(json!({"body": "Too long", "time": {"minutes": 2000}})),
        )
        .await;
    assert_eq!(code, StatusCode::UNPROCESSABLE_ENTITY);
    let comments = world
        .ok(&ada, "GET", &format!("/tasks/{}/comments", id(&task)), None)
        .await;
    assert_eq!(comments["items"].as_array().unwrap().len(), 1);

    // Deleting the comment keeps the time and clears the link.
    world
        .ok(
            &ada,
            "DELETE",
            &format!(
                "/tasks/{}/comments/{}?expected_version=0",
                id(&task),
                id(&comment)
            ),
            None,
        )
        .await;
    let time = time_of(&world, &ada, &task).await;
    assert_eq!(time["total_minutes"], json!(75));
    assert_eq!(time["items"][0]["comment_id"], Value::Null);
}

#[tokio::test]
async fn time_tracking_is_a_field_the_project_shows() {
    let world = Fixture::new().await;
    let owner = &world.owner;
    let task = world.task(owner, "Work", json!({})).await;
    let entries = format!("/tasks/{}/time-entries", id(&task));
    let comments = format!("/tasks/{}/comments", id(&task));
    let off = "Time tracking is off in this project. Add the Time tracking field to the project.";

    // Off: no new time, and `/spend` writes no comment either.
    let (code, body) = world.call(owner, "POST", &entries, Some(json!({"minutes": 30}))).await;
    assert_eq!((code, body["detail"].as_str()), (StatusCode::UNPROCESSABLE_ENTITY, Some(off)));
    let (code, body) = world
        .call(owner, "POST", &comments, Some(json!({"body": "Spent", "time": {"minutes": 30}})))
        .await;
    assert_eq!((code, body["detail"].as_str()), (StatusCode::UNPROCESSABLE_ENTITY, Some(off)));
    let written: i64 = sqlx::query_scalar("SELECT COUNT(*) FROM task_comments")
        .fetch_one(world.database.pool())
        .await
        .unwrap();
    assert_eq!(written, 0);

    // On: a workspace has one time tracking field, whatever its name.
    let field = time_tracking(&world, owner, &world.project_id).await;
    let (code, body) = world
        .call(owner, "POST", "/task-fields", Some(json!({"name": "Hours", "kind": "time_tracking"})))
        .await;
    assert_eq!(
        (code, body["detail"].as_str()),
        (StatusCode::UNPROCESSABLE_ENTITY, Some("The workspace already has a Time tracking field."))
    );
    world.ok(owner, "POST", &entries, Some(json!({"minutes": 90, "worked_on": "2026-11-10"}))).await;
    world
        .ok(owner, "POST", &comments, Some(json!({"body": "Spent", "time": {"minutes": 30}})))
        .await;

    // The task's value is its logged minutes; nobody sets it.
    let detail = world.ok(owner, "GET", &format!("/tasks/{}", id(&task)), None).await;
    assert_eq!(detail["field_values"], json!([{"field_id": field, "value": 120}]));
    let (code, body) = world
        .call(owner, "PUT", &format!("/tasks/{}/fields/{field}", id(&task)), Some(json!({"value": 5})))
        .await;
    assert_eq!(code, StatusCode::UNPROCESSABLE_ENTITY, "{body}");

    // Off again: logged time stays readable and editable, and the task still shows it.
    world
        .ok(owner, "PUT", &format!("/projects/{}/fields", world.project_id), Some(json!({"field_ids": []})))
        .await;
    let (code, _) = world.call(owner, "POST", &entries, Some(json!({"minutes": 30}))).await;
    assert_eq!(code, StatusCode::UNPROCESSABLE_ENTITY);
    let logged = world.ok(owner, "GET", &entries, None).await;
    let first = logged["items"][0]["id"].as_str().unwrap().to_owned();
    let entry = logged["items"][0].clone();
    world
        .ok(
            owner,
            "PATCH",
            &format!("/time-entries/{first}"),
            Some(json!({"minutes": 60, "expected_version": entry["version"]})),
        )
        .await;
    let detail = world.ok(owner, "GET", &format!("/tasks/{}", id(&task)), None).await;
    assert_eq!(detail["field_values"], json!([{"field_id": field, "value": 90}]));
}
