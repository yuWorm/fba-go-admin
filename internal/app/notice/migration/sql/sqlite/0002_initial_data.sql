insert into sys_menu (id, title, name, path, sort, icon, type, component, perms, status, display, cache, link, remark, parent_id, created_time, updated_time)
values
(62, 'notice.menu', 'PluginNotice', '/plugins/notice', 9, 'fe:notice-push', 1, '/plugins/notice/views/index', 'sys:notice:view', 1, 1, 1, '', null, (select id from sys_menu where name = 'System'), '2025-06-26 20:29:06', null),
(63, '新增', 'AddNotice', null, 0, null, 2, null, 'sys:notice:add', 1, 0, 1, '', null, 62, '2025-06-26 20:29:06', null),
(64, '修改', 'EditNotice', null, 0, null, 2, null, 'sys:notice:edit', 1, 0, 1, '', null, 62, '2025-06-26 20:29:06', null),
(65, '删除', 'DeleteNotice', null, 0, null, 2, null, 'sys:notice:del', 1, 0, 1, '', null, 62, '2025-06-26 20:29:06', null);

insert into sys_notice (id, title, type, status, content, created_time, updated_time)
values (1, 'hahahahahaahahaha', 0, 1, '你好😄

```
print(''fba yyds'')
```

⚡⚡⚡

| col1 | col2 | col3 |
| ---- | ---- | ---- |
|      |      |      |
|      |      |      |

* 1
* 2
* 3
', '2025-12-15 15:33:16', null);
