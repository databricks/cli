CREATE OR REFRESH STREAMING TABLE orders AS
SELECT * FROM STREAM read_files('${landing_path}', format => 'json');
