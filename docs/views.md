# Views and metric views in bundles

`resources.views` manages Unity Catalog views defined by a SQL query, and
`resources.metric_views` manages Unity Catalog
[metric views](https://docs.databricks.com/aws/en/metric-views/), defined in
YAML. Neither has a REST API for its definition, so the CLI manages both with
SQL DDL through the Statement Execution API, on the resource's `warehouse_id`.
Grants go through the Unity Catalog permissions API, as for other Unity Catalog
resources.

```yaml
bundle:
  name: sales

variables:
  warehouse_id:
    lookup:
      warehouse: "Shared warehouse"

resources:
  views:
    recent_orders:
      catalog_name: main
      schema_name: analytics
      name: recent_orders
      warehouse_id: ${var.warehouse_id}
      comment: Orders of the last week
      query: |
        SELECT o_orderkey, o_totalprice, o_orderdate
        FROM samples.tpch.orders
        WHERE o_orderdate >= current_date() - INTERVAL 7 DAYS
  metric_views:
    order_metrics:
      catalog_name: main
      schema_name: analytics
      name: order_metrics
      warehouse_id: ${var.warehouse_id}
      file_path: order_metrics.metricview.yaml
      grants:
        - principal: account users
          privileges:
            - SELECT
```

## Warehouse

Every `views` and `metric_views` resource requires `warehouse_id`, which can be
a literal ID, a variable (such as `lookup.warehouse`), or a reference to a
warehouse defined in the same bundle (`${resources.sql_warehouses.<key>.id}`).
Metric views need a Pro or Serverless SQL warehouse on Databricks Runtime 16.4
or later.

`warehouse_id` is execution compute rather than view metadata: changing it
updates state without running SQL DDL or recreating the view, and persisting it
in state lets `bundle destroy` and resource removals run without needing the
view in the configuration.

## Views

Set exactly one of `query` or `file_path`. `file_path` points to a `.sql` file,
relative to the configuration file that sets it, and is loaded into `query`
before variables resolve, so that variables in the file resolve too.

The query is passed to the backend as written, apart from the whitespace,
comments, and semicolons around it, which the backend does not store either.
The other fields set the view header:

- `comment` sets the view comment.
- `columns` names the columns of the query's output and sets their comments.
  Without it, the backend takes the column names from the query, and the plan
  ignores them. A comment removed from a declared column is cleared.
- `schema_binding` is `BINDING`, `COMPENSATION`, `EVOLUTION`, or
  `TYPE EVOLUTION`, in any case and with underscores for spaces. Without it, the
  view has the backend's default, `COMPENSATION`.
- `properties` sets table properties (see [Table properties](#table-properties)).

## Metric views

Set exactly one of `spec` or `file_path`. `spec` holds the definition as a YAML
string or as an inline mapping; `file_path` points to a YAML file, such as
`order_metrics.metricview.yaml`, which is loaded before variables resolve.

The definition is not modeled by the CLI: it is passed to the backend as
written, so every version of the format and every field, including ones that
are newer than the CLI, can be deployed. An inline mapping, or a complex
variable that holds one, is written out as YAML once variables resolve, with
its keys in order and its scalars with their YAML types, so an unquoted
`version: 1.0` stays `1.0` and a variable value is quoted as YAML requires.
Deploy-time resource references in an inline mapping are double-quoted and
substituted as text. Quote dates in an inline mapping, or use a YAML string or
file: an unquoted date in an inline mapping fails to load.

Initialization checks only what it must to deploy the definition safely: a
single YAML mapping in UTF-8, without duplicate keys, merge keys, or cyclic
aliases, without both `fields` and its alias `dimensions`, and without
`materialization.dry_run: true`, which only temporary metric views support. The
backend validates the rest.

`comment` and `properties` set the view comment and table properties in the
view header (see [Table properties](#table-properties)). A top-level `comment`
in the definition is moved to the resource's `comment`, which is set in the
view header. Setting the comment in both places, also as an
empty `comment` on the resource, is an error.
The plan compares the definition with the one the backend reports after
applying the rewrites that the backend makes when it stores a definition, so
those rewrites are not drift.

## Table properties

`properties` sets table properties on a view or a metric view, as a mapping of
strings to strings:

```yaml
resources:
  metric_views:
    order_metrics:
      catalog_name: main
      schema_name: analytics
      name: order_metrics
      file_path: order_metrics.metricview.yaml
      properties:
        team: sales
        tier: gold
```

A property is managed once the config declares it, also with an empty value:
a changed value is set again, and a property removed from the config is
removed. Properties set outside the bundle that the config does not declare
are left in place and are not drift, and neither are the ones that the backend
adds itself, such as the `metric_view.*` properties that describe a metric
view's source.

Keys that the backend sets or reserves cannot be declared: `comment`, `owner`,
`transient_lastDdlTime`, and keys that start with `metric_view.`, `view.`,
`spark.sql.`, or `spark.internal.`, in any case. The backend does not reject
them, so initialization does, as well as an empty key. Set the comment with
`comment` instead.

Properties change in place with `ALTER VIEW ... SET TBLPROPERTIES` and
`ALTER VIEW ... UNSET TBLPROPERTIES IF EXISTS`, which keep the definition, the
other properties, and the grants, and leave the materializations of a metric
view untouched. The exception is a view update that replaces the view with
`CREATE OR REPLACE VIEW` (see [Lifecycle](#lifecycle)), which sets the
declared properties in the same statement. Because that statement drops the
properties it omits, it also sets again the ones set outside the bundle that
the config does not declare.

## References and variables

Bundle variables (`${var.*}`, `${bundle.*}`, `${workspace.*}`) resolve in the
query and the definition, also in a file. In a file they are replaced as text.
`file_path` can use bundle variables, but not a reference that resolves only at
deploy time. A sensitive variable cannot be used, also not in a key of an inline
mapping, because the definition is stored in plain text.

Resource references such as `${resources.schemas.s.name}` or
`${resources.views.v.id}` resolve at deploy time. A reference to another
resource makes the deploy create or update that resource first, so a view can
select from another view or table of the same bundle, and a metric view can use
a view of the bundle as its `source`.

## Lifecycle

| Operation | Views | Metric views |
|---|---|---|
| Create | `CREATE VIEW`, with the comment, columns, schema binding, and properties; it fails if the name is taken | `CREATE VIEW ... WITH METRICS LANGUAGE YAML TBLPROPERTIES (...) AS $$...$$`, with the comment and properties; it fails if the name is taken |
| Update the query or definition | `ALTER VIEW ... AS` when the view declares no columns or schema binding | `ALTER VIEW ... AS $$...$$` |
| Update the comment | `COMMENT ON TABLE` | `COMMENT ON TABLE` |
| Update the properties | `ALTER VIEW ... SET TBLPROPERTIES` and `UNSET TBLPROPERTIES IF EXISTS` | same |
| Update the columns or schema binding, or the query of a view that declares them | `CREATE OR REPLACE VIEW`, which also applies the other changes | not applicable |
| Rename | the update, if any, then `ALTER VIEW ... RENAME TO` | the update, if any, then `ALTER VIEW ... RENAME TO` |
| Read | `information_schema.tables`, then `DESCRIBE TABLE EXTENDED ... AS JSON` | same |
| Delete | `information_schema.tables`, then `DROP VIEW` | same |

An update runs only the statements for the fields that change, in the order of
the table. Statements run with the view's catalog and schema as the default
namespace, so an unqualified table name resolves next to the view. Each update
keeps the view, its grants, and the comments it does not change: `ALTER VIEW
... AS` and `CREATE OR REPLACE VIEW` keep a comment that the statement omits,
so a removed comment is cleared with `COMMENT ON TABLE ... IS NULL`, and a
removed column comment of a view with `COMMENT ON COLUMN ... IS NULL`. A
metric view column comment that the definition drops is cleared with an empty
comment in the `ALTER VIEW` body. Delete refuses to drop an object of the other type.

A create statement that fails without saying whether it landed, such as one
that times out, is recovered: the view is read back with SQL, used if the
deploying user created it during this deploy, and created again if it is
missing. Otherwise, a deploy does not take over a view with the same name that
it did not create.

The resource ID is the full name, `<catalog>.<schema>.<name>`. Names are
case-insensitive, so a change in case alone changes nothing. A name part must
not be empty or contain a dot, and no two views or metric views in a bundle can
have the same full name, because they share one namespace. Names are compared
case-insensitively, also when a part names or refers to a catalog or schema of
the bundle.

- A new `name` renames the view in the schema that holds it, which needs no
  approval. Other changes are applied first, under the old name, so if they
  fail the view is not renamed. If the new name is taken, the rename fails.
- A renamed catalog or schema in the same bundle moves the view with it.
- Moving the view to another catalog or schema drops it and creates it there.
  This is a destructive action that needs approval.

`grants` use the `table` securable type and are kept across updates and
renames. `bundle deployment bind` binds an existing view of the right type; its
existence check uses the Unity Catalog tables API. A `run_as` identity that
differs from the deployment identity is rejected, also with
`experimental.use_legacy_run_as`, because the deployment identity owns the view
and queries read its sources with the owner's privileges.

## Permissions

Minimum privileges for the deployment identity:

| Scope | Minimum privileges |
|---|---|
| SQL warehouse (`warehouse_id`) | `CAN USE` |
| Catalog | `USE CATALOG` |
| Schema | `USE SCHEMA` and `CREATE TABLE`; for a materialized metric view, also `CREATE MATERIALIZED VIEW` |
| View or metric view | `OWNER`, which the creator gets. `ALTER VIEW`, `CREATE OR REPLACE VIEW`, and `COMMENT ON TABLE` require it; to manage a bound view, transfer its ownership to the deployment identity first |
| Source tables, views, and functions | `USE CATALOG`, `USE SCHEMA`, and `SELECT` (`EXECUTE` for functions), kept for as long as the view is queried |
| Grants | `OWNER`, `MANAGE`, or `MANAGE_ACCESS_CONTROL` on the view |

## Limitations

- Deployment history does not accept `views.` and `metric_views.` resource keys
  yet. With deployment history enabled, a deploy that creates, changes, or
  deletes a view or its grants records no history version, for any resource in
  the bundle: it warns, or fails when deployment history also holds the bundle's
  state.
