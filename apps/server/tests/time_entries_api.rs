//! Time logged on tasks (port of upstream #95): members log, edit and delete their own time,
//! `time.manage` (owners and admins) covers other members' time, nobody reaches the time of a task
//! they do not see, and a task shows its own and its live sub-issues' totals.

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

#[tokio::test]
async fn members_manage_their_own_time_and_admins_everyones() {
    let world = Fixture::new().await;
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
