//! Docs databases for API tokens and MCP (spec P3 14.3): read the schema, query rows, and add,
//! change and trash rows as the token's creator. The scopes are those of docs.
use std::collections::{BTreeMap, HashMap, HashSet};

use orbit_platform::{Id, Row, TimestampMillis};
use serde_json::{Map, Value};

use super::{Authorized, DocPatch, Result, TokenApiError, hidden_page, validate_doc_input};
use crate::collab::markdown_merge::{MAX_BLOCKS, block_count};
use crate::repositories::api_tokens::ApiTokenScope;
use crate::repositories::databases::{
    AgentDatabase, AgentQuery, AgentRow, AgentRowPage, DatabaseError, DatabaseRepository, NewRow,
    RowPlacement,
};
use crate::repositories::pages::{PageChanges, PageError, PageRecord, revision};

impl From<DatabaseError> for TokenApiError {
    fn from(error: DatabaseError) -> Self {
        match error {
            DatabaseError::NotFound => Self::NotAvailable,
            DatabaseError::Unavailable(error) => Self::Internal(error.to_string()),
            DatabaseError::Corrupt => Self::Internal("stored database data is invalid".to_owned()),
            error => Self::Database(error),
        }
    }
}

#[derive(Debug, Default)]
pub struct NewDatabaseRow {
    pub title: String,
    /// By property name or id, as agents write them.
    pub values: Map<String, Value>,
    /// The row's body; with a template, it replaces the template's body.
    pub markdown: String,
    pub template_id: Option<Id>,
}

#[derive(Debug, Default)]
pub struct DatabaseRowPatch {
    pub title: Option<String>,
    pub values: Map<String, Value>,
}

impl Authorized<'_> {
    /// The repository, when the credential has `scope` and may see the database: an external
    /// agent only reads and writes databases in the teamspaces of its card (`crate::agent_scope`),
    /// as its docs.
    async fn databases(&self, scope: ApiTokenScope, database_id: Id) -> Result<DatabaseRepository> {
        let pages = self.content(scope, &self.api.pages)?;
        self.doc_allowed(pages, database_id).await?;
        Ok(DatabaseRepository::new(self.api.tasks.database().clone()))
    }

    /// An external agent's relation writes: each relation property among `property_ids` must
    /// target a database it may see, so it cannot link rows of (or probe) other teamspaces.
    async fn relation_targets_allowed(&self, property_ids: &[Id]) -> Result<()> {
        if self.principal.agent.is_none() {
            return Ok(());
        }
        for property_id in property_ids {
            let config: Option<String> = sqlx::query_scalar(
                "SELECT config_json FROM database_properties WHERE id = $1 AND type = 'relation'",
            )
            .bind(property_id.to_string())
            .fetch_optional(self.api.tasks.database().pool())
            .await?;
            let target = config
                .and_then(|config| serde_json::from_str::<Value>(&config).ok())
                .and_then(|config| config["database_id"].as_str()?.parse::<Id>().ok());
            if let Some(target) = target {
                let pages = self.content(ApiTokenScope::DocsRead, &self.api.pages)?;
                self.doc_allowed(pages, target).await?;
            }
        }
        Ok(())
    }

    /// An external agent sees related pages only in the teamspaces of its card: a relation to a
    /// database outside them shows no pages (they count in `hidden_links`), and the rollups of
    /// such a relation and the database's formulas (which can read through any relation) show
    /// `null`. Other `{id, title}` pages outside the card drop out the same way.
    async fn hide_related_for_agent(&self, database_id: Id, rows: &mut [AgentRow]) -> Result<()> {
        if self.principal.agent.is_none() || rows.is_empty() {
            return Ok(());
        }
        let allowed = self.agent_teamspaces().await?;
        let pool = self.api.tasks.database().pool();
        let workspace = self.principal.workspace_id.to_string();
        let mut spaces: HashMap<String, bool> = HashMap::new();
        let mut allowed_page = async |id: &str| -> Result<bool> {
            if let Some(ok) = spaces.get(id) {
                return Ok(*ok);
            }
            let teamspace: Option<Option<String>> =
                sqlx::query("SELECT teamspace_id FROM pages WHERE id = $1 AND workspace_id = $2")
                    .bind(id)
                    .bind(&workspace)
                    .fetch_optional(pool)
                    .await?
                    .map(|row| row.get("teamspace_id"));
            let ok = teamspace
                .flatten()
                .and_then(|space| space.parse::<Id>().ok())
                .is_some_and(|space| allowed.contains(&space));
            spaces.insert(id.to_owned(), ok);
            Ok(ok)
        };
        // The keys of `values` are property names, or ids where two properties share a name.
        let properties = sqlx::query(
            "SELECT id, name, type, config_json FROM database_properties WHERE database_id = $1",
        )
        .bind(database_id.to_string())
        .fetch_all(pool)
        .await?;
        let mut names: HashMap<String, usize> = HashMap::new();
        for property in &properties {
            *names.entry(property.get::<String, _>("name")).or_default() += 1;
        }
        let key_of = |property: &sqlx::any::AnyRow| {
            let name: String = property.get("name");
            if names[&name] > 1 {
                property.get("id")
            } else {
                name
            }
        };
        let config = |property: &sqlx::any::AnyRow| {
            serde_json::from_str::<Value>(&property.get::<String, _>("config_json"))
                .unwrap_or_default()
        };
        let mut foreign = HashSet::new();
        for property in properties
            .iter()
            .filter(|property| property.get::<String, _>("type") == "relation")
        {
            let target = config(property)["database_id"]
                .as_str()
                .unwrap_or_default()
                .to_owned();
            if !allowed_page(&target).await? {
                foreign.insert(property.get::<String, _>("id"));
            }
        }
        let mut blanked = HashSet::new();
        let mut emptied = HashSet::new();
        for property in &properties {
            let id: String = property.get("id");
            match property.get::<String, _>("type").as_str() {
                "relation" if foreign.contains(&id) => {
                    emptied.insert(key_of(property));
                }
                "rollup"
                    if config(property)["relation_property_id"]
                        .as_str()
                        .is_some_and(|relation| foreign.contains(relation)) =>
                {
                    blanked.insert(key_of(property));
                }
                "formula" if !foreign.is_empty() => {
                    blanked.insert(key_of(property));
                }
                _ => {}
            }
        }
        for row in rows.iter_mut() {
            for (key, value) in &mut row.values {
                if blanked.contains(key) {
                    *value = Value::Null;
                    continue;
                }
                let Some(items) = value.as_array_mut() else {
                    continue;
                };
                let before = items.len();
                if emptied.contains(key) {
                    items.clear();
                } else {
                    let mut kept = Vec::with_capacity(before);
                    for item in items.drain(..) {
                        match related_page_id(&item) {
                            Some(id) if !allowed_page(id).await? => {}
                            _ => kept.push(item),
                        }
                    }
                    *items = kept;
                }
                let hidden = (before - items.len()) as u64;
                if hidden > 0 {
                    *row.hidden_links.entry(key.clone()).or_default() += hidden;
                }
            }
        }
        Ok(())
    }

    pub async fn get_database(&self, database_id: Id) -> Result<AgentDatabase> {
        let databases = self.databases(ApiTokenScope::DocsRead, database_id).await?;
        let p = self.principal;
        Ok(databases
            .agent_database(
                p.workspace_id,
                database_id,
                p.actor_id,
                &self.api.web_origin,
            )
            .await?)
    }

    pub async fn query_database(&self, database_id: Id, query: AgentQuery) -> Result<AgentRowPage> {
        let databases = self.databases(ApiTokenScope::DocsRead, database_id).await?;
        if query
            .cursor
            .as_ref()
            .is_some_and(|cursor| cursor.len() > 200)
        {
            return Err(DatabaseError::Invalid {
                field: "cursor".to_owned(),
            }
            .into());
        }
        let p = self.principal;
        let mut page = databases
            .agent_query(
                p.workspace_id,
                database_id,
                p.actor_id,
                query,
                &self.api.web_origin,
            )
            .await?;
        self.hide_related_for_agent(database_id, &mut page.items)
            .await?;
        Ok(page)
    }

    /// Adds a row, last in the manual order. The body is written after the row, so a body that
    /// fails leaves the row without it.
    pub async fn create_database_row(
        &self,
        database_id: Id,
        input: NewDatabaseRow,
    ) -> Result<AgentRow> {
        let databases = self
            .databases(ApiTokenScope::DocsWrite, database_id)
            .await?;
        validate_doc_input(Some(&input.title), None, Some(&input.markdown))?;
        let markdown = input.markdown.trim();
        if !markdown.is_empty() && block_count(&self.blocks(markdown).await?) > MAX_BLOCKS {
            return Err(PageError::TooLarge.into());
        }
        let p = self.principal;
        let values = databases
            .agent_values(p.workspace_id, database_id, p.actor_id, &input.values)
            .await?;
        let ids: Vec<Id> = values.iter().map(|(id, _)| *id).collect();
        self.relation_targets_allowed(&ids).await?;
        let named = |error| DatabaseRepository::agent_value_error(error, &input.values, &ids);
        let row = NewRow {
            title: input.title,
            icon: None,
            values,
            placement: RowPlacement::Last,
        };
        let now = TimestampMillis::now();
        let row = match input.template_id {
            Some(template_id) => databases
                .create_row_from_template(
                    p.workspace_id,
                    database_id,
                    p.actor_id,
                    row,
                    template_id,
                    None,
                    self.request_id,
                    now,
                )
                .await
                .map_err(named)?,
            None => databases
                .create_row(
                    p.workspace_id,
                    database_id,
                    p.actor_id,
                    row,
                    self.request_id,
                    now,
                )
                .await
                .map_err(named)?,
        };
        if !markdown.is_empty() {
            let page = self.row_page(row.id).await?;
            let patch = DocPatch {
                markdown: Some(input.markdown),
                ..DocPatch::default()
            };
            self.update_doc(row.id, revision(page.version, page.updated_at), patch)
                .await?;
        }
        let row = databases
            .agent_row(
                p.workspace_id,
                database_id,
                row.id,
                p.actor_id,
                &self.api.web_origin,
            )
            .await?;
        self.agent_row_view(database_id, row).await
    }

    async fn agent_row_view(&self, database_id: Id, row: AgentRow) -> Result<AgentRow> {
        let mut rows = [row];
        self.hide_related_for_agent(database_id, &mut rows).await?;
        let [row] = rows;
        Ok(row)
    }

    /// Writes values (last write wins, as in the web app) and then the title.
    pub async fn update_database_row(
        &self,
        database_id: Id,
        row_id: Id,
        patch: DatabaseRowPatch,
    ) -> Result<AgentRow> {
        let databases = self
            .databases(ApiTokenScope::DocsWrite, database_id)
            .await?;
        if patch.values.is_empty() && patch.title.is_none() {
            return Err(TokenApiError::Invalid("Send values or a title"));
        }
        validate_doc_input(patch.title.as_deref(), None, None)?;
        let p = self.principal;
        let origin = &self.api.web_origin;
        databases
            .agent_row(p.workspace_id, database_id, row_id, p.actor_id, origin)
            .await?;
        if !patch.values.is_empty() {
            let values = databases
                .agent_values(p.workspace_id, database_id, p.actor_id, &patch.values)
                .await?;
            let ids: Vec<Id> = values.iter().map(|(id, _)| *id).collect();
            self.relation_targets_allowed(&ids).await?;
            databases
                .update_values(
                    p.workspace_id,
                    database_id,
                    row_id,
                    p.actor_id,
                    values,
                    self.request_id,
                    TimestampMillis::now(),
                )
                .await
                .map_err(|error| {
                    DatabaseRepository::agent_value_error(error, &patch.values, &ids)
                })?;
        }
        if let Some(title) = patch.title {
            let pages = self.content(ApiTokenScope::DocsWrite, &self.api.pages)?;
            let page = self.row_page(row_id).await?;
            pages
                .update_page_at_revision(
                    p.workspace_id,
                    row_id,
                    p.actor_id,
                    revision(page.version, page.updated_at),
                    PageChanges {
                        title: Some(title),
                        ..PageChanges::default()
                    },
                    self.request_id,
                    TimestampMillis::now(),
                )
                .await?;
        }
        let row = databases
            .agent_row(p.workspace_id, database_id, row_id, p.actor_id, origin)
            .await?;
        self.agent_row_view(database_id, row).await
    }

    /// Moves live rows of the database to the trash; returns how many.
    pub async fn trash_database_rows(&self, database_id: Id, row_ids: &[Id]) -> Result<u64> {
        // REST trashes with `docs:write`, MCP with `docs:manage` (as `delete_doc`).
        let pages = self.docs_to_manage()?;
        self.doc_allowed(pages, database_id).await?;
        let databases = DatabaseRepository::new(self.api.tasks.database().clone());
        let p = self.principal;
        Ok(databases
            .agent_trash_rows(
                p.workspace_id,
                database_id,
                p.actor_id,
                row_ids,
                self.request_id,
                TimestampMillis::now(),
            )
            .await?)
    }

    /// The values of `page` when it is a row of a database, as `query_database` shows them.
    pub(super) async fn row_values(
        &self,
        page: &PageRecord,
    ) -> Result<Option<BTreeMap<String, Value>>> {
        let Some(database_id) = page.database_id else {
            return Ok(None);
        };
        let p = self.principal;
        let databases = DatabaseRepository::new(self.api.tasks.database().clone());
        match databases
            .agent_row(
                p.workspace_id,
                database_id,
                page.id,
                p.actor_id,
                &self.api.web_origin,
            )
            .await
        {
            Ok(row) => Ok(Some(self.agent_row_view(database_id, row).await?.values)),
            Err(error @ (DatabaseError::Unavailable(_) | DatabaseError::Corrupt)) => {
                Err(error.into())
            }
            // A template of the database, or a database the reader cannot see.
            Err(_) => Ok(None),
        }
    }

    async fn row_page(&self, row_id: Id) -> Result<PageRecord> {
        let pages = self.content(ApiTokenScope::DocsWrite, &self.api.pages)?;
        let p = self.principal;
        pages
            .get_page(p.workspace_id, row_id, p.actor_id)
            .await
            .map_err(hidden_page)
    }
}

/// The page id of a related page as values show it (`{id, title}`); `None` for anything else.
fn related_page_id(item: &Value) -> Option<&str> {
    let object = item.as_object()?;
    (object.len() == 2 && object.contains_key("title"))
        .then(|| object.get("id")?.as_str())
        .flatten()
}
