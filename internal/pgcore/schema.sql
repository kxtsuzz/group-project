CREATE TABLE IF NOT EXISTS pgcore_projects (
 project_id text PRIMARY KEY CHECK (project_id <> ''), name text NOT NULL CHECK (btrim(name)<>'')
);
CREATE TABLE IF NOT EXISTS pgcore_members (
 project_id text NOT NULL REFERENCES pgcore_projects(project_id), user_id text NOT NULL CHECK(user_id<>''),
 role text NOT NULL CHECK(role IN ('owner','admin','editor','viewer')), PRIMARY KEY(project_id,user_id)
);
CREATE TABLE IF NOT EXISTS pgcore_boards (
 project_id text NOT NULL REFERENCES pgcore_projects(project_id), board_id integer NOT NULL CHECK(board_id>=0),
 name text NOT NULL CHECK(btrim(name)<>''), PRIMARY KEY(project_id,board_id)
);
CREATE TABLE IF NOT EXISTS pgcore_columns (
 project_id text NOT NULL, board_id integer NOT NULL, column_id integer NOT NULL CHECK(column_id>=0),
 name text NOT NULL CHECK(btrim(name)<>''), PRIMARY KEY(project_id,board_id,column_id),
 FOREIGN KEY(project_id,board_id) REFERENCES pgcore_boards(project_id,board_id)
);
CREATE TABLE IF NOT EXISTS pgcore_tasks (
 project_id text NOT NULL, board_id integer NOT NULL, task_id integer NOT NULL CHECK(task_id>0),
 column_id integer NOT NULL, position integer NOT NULL CHECK(position>0), title text NOT NULL CHECK(btrim(title)<>'' AND char_length(title)<=120),
 PRIMARY KEY(project_id,board_id,task_id), UNIQUE(project_id,board_id,column_id,position),
 FOREIGN KEY(project_id,board_id,column_id) REFERENCES pgcore_columns(project_id,board_id,column_id)
);