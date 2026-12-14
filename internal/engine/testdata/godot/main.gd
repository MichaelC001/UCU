extends Control
# A field in the upper half of the window, and a button in the lower half that opens a small
# window with a field of its own. What they hold is in the file UCU_GODOT_OUT, as JSON.

var field := LineEdit.new()
var small := ConfirmationDialog.new()
var inner := LineEdit.new()


func _ready() -> void:
	set_anchors_and_offsets_preset(Control.PRESET_FULL_RECT)
	var box := VBoxContainer.new()
	box.set_anchors_and_offsets_preset(Control.PRESET_FULL_RECT)
	add_child(box)
	var open := Button.new()
	open.text = "Open"
	open.focus_mode = Control.FOCUS_NONE
	open.pressed.connect(func() -> void:
		small.popup_centered(Vector2i(500, 200))
		inner.grab_focus())
	for part: Control in [field, open]:
		part.size_flags_vertical = Control.SIZE_EXPAND_FILL
		box.add_child(part)
	small.title = "ucu small"
	small.add_child(inner)
	add_child(small)
	small.visibility_changed.connect(save)
	for edit: LineEdit in [field, inner]:
		edit.text_changed.connect(func(_text: String) -> void: save())
	field.grab_focus()
	save()


func save() -> void:
	var file := FileAccess.open(OS.get_environment("UCU_GODOT_OUT"), FileAccess.WRITE)
	file.store_string(JSON.stringify({"field": field.text, "inner": inner.text, "open": small.visible}))
	file.close()
