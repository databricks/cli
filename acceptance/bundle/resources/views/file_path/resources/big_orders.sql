-- A reference to another view of the bundle orders the deploy.
SELECT * FROM ${resources.views.recent_orders.id} WHERE o_totalprice > 1000
