package bus

import (
	"fmt"
	"regexp"
	"strings"
)

var emojiRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_+-]*$`)

var shortcodeRe = regexp.MustCompile(`:([a-z0-9_+-]+)(?:::skin-tone-[2-6])?:`)

const emojiTable = `thumbs_up 👍
thumbs_down 👎
heart ❤
eyes 👀
white_check_mark ✅
tada 🎉
smile 😄
grinning 😀
smiley 😃
grin 😁
laughing 😆
sweat_smile 😅
joy 😂
rolling_on_the_floor_laughing 🤣
slightly_smiling_face 🙂
upside_down_face 🙃
wink 😉
blush 😊
innocent 😇
heart_eyes 😍
star-struck 🤩
kissing_heart 😘
yum 😋
stuck_out_tongue 😛
stuck_out_tongue_winking_eye 😜
zany_face 🤪
money_mouth_face 🤑
hugging_face 🤗
hand_over_mouth 🤭
shushing_face 🤫
thinking_face 🤔
zipper_mouth_face 🤐
face_with_raised_eyebrow 🤨
neutral_face 😐
expressionless 😑
no_mouth 😶
smirk 😏
unamused 😒
face_with_rolling_eyes 🙄
grimacing 😬
relieved 😌
pensive 😔
sleepy 😪
sleeping 😴
mask 😷
nauseated_face 🤢
face_vomiting 🤮
sneezing_face 🤧
hot_face 🥵
cold_face 🥶
woozy_face 🥴
dizzy_face 😵
exploding_head 🤯
cowboy_hat_face 🤠
partying_face 🥳
sunglasses 😎
nerd_face 🤓
monocle_face 🧐
confused 😕
worried 😟
slightly_frowning_face 🙁
open_mouth 😮
hushed 😯
astonished 😲
flushed 😳
pleading_face 🥺
fearful 😨
cold_sweat 😰
cry 😢
sob 😭
scream 😱
confounded 😖
persevere 😣
disappointed 😞
sweat 😓
weary 😩
tired_face 😫
yawning_face 🥱
triumph 😤
rage 😡
angry 😠
skull 💀
poop 💩
clown_face 🤡
ghost 👻
alien 👽
robot_face 🤖
see_no_evil 🙈
hear_no_evil 🙉
speak_no_evil 🙊
wave 👋
raised_back_of_hand 🤚
raised_hand ✋
vulcan_salute 🖖
ok_hand 👌
pinching_hand 🤏
v ✌
crossed_fingers 🤞
the_horns 🤘
call_me_hand 🤙
point_left 👈
point_right 👉
point_up_2 👆
point_down 👇
point_up ☝
fist 👊
facepunch 👊
raised_hands 🙌
clap 👏
open_hands 👐
handshake 🤝
pray 🙏
writing_hand ✍
muscle 💪
brain 🧠
eye 👁
tongue 👅
lips 👄
baby 👶
man 👨
woman 👩
person_shrugging 🤷
shrug 🤷
person_facepalming 🤦
facepalm 🤦
dancer 💃
runner 🏃
orange_heart 🧡
yellow_heart 💛
green_heart 💚
blue_heart 💙
purple_heart 💜
black_heart 🖤
white_heart 🤍
broken_heart 💔
two_hearts 💕
sparkling_heart 💖
heartpulse 💗
100 💯
anger 💢
boom 💥
collision 💥
dizzy 💫
sweat_drops 💦
dash 💨
speech_balloon 💬
thought_balloon 💭
zzz 💤
fire 🔥
sparkles ✨
star ⭐
star2 🌟
zap ⚡
rainbow 🌈
sunny ☀
cloud ☁
umbrella ☔
snowflake ❄
ocean 🌊
earth_americas 🌎
globe_with_meridians 🌐
crescent_moon 🌙
rocket 🚀
airplane ✈
car 🚗
ship 🚢
construction 🚧
rotating_light 🚨
checkered_flag 🏁
triangular_flag_on_post 🚩
trophy 🏆
medal 🏅
first_place_medal 🥇
dart 🎯
game_die 🎲
video_game 🎮
jigsaw 🧩
art 🎨
musical_note 🎵
notes 🎶
microphone 🎤
headphones 🎧
gift 🎁
balloon 🎈
confetti_ball 🎊
birthday 🎂
cake 🍰
coffee ☕
tea 🍵
beer 🍺
beers 🍻
wine_glass 🍷
champagne 🍾
pizza 🍕
hamburger 🍔
taco 🌮
popcorn 🍿
doughnut 🍩
cookie 🍪
apple 🍎
banana 🍌
avocado 🥑
hot_pepper 🌶
seedling 🌱
evergreen_tree 🌲
deciduous_tree 🌳
cactus 🌵
four_leaf_clover 🍀
fallen_leaf 🍂
rose 🌹
sunflower 🌻
cherry_blossom 🌸
dog 🐶
cat 🐱
mouse 🐭
rabbit 🐰
fox_face 🦊
bear 🐻
panda_face 🐼
koala 🐨
tiger 🐯
lion_face 🦁
cow 🐮
pig 🐷
frog 🐸
monkey_face 🐵
chicken 🐔
penguin 🐧
bird 🐦
eagle 🦅
owl 🦉
unicorn_face 🦄
bee 🐝
bug 🐛
butterfly 🦋
snail 🐌
turtle 🐢
snake 🐍
octopus 🐙
whale 🐳
dolphin 🐬
fish 🐟
shark 🦈
sloth 🦥
otter 🦦
t-rex 🦖
sauropod 🦕
dragon 🐉
hourglass ⌛
hourglass_flowing_sand ⏳
alarm_clock ⏰
stopwatch ⏱
calendar 📆
date 📅
spiral_calendar_pad 🗓
memo 📝
pencil 📝
pencil2 ✏
pen 🖊
clipboard 📋
pushpin 📌
round_pushpin 📍
paperclip 📎
link 🔗
scissors ✂
file_folder 📁
open_file_folder 📂
page_facing_up 📄
bookmark_tabs 📑
books 📚
book 📖
notebook 📓
newspaper 📰
chart_with_upwards_trend 📈
chart_with_downwards_trend 📉
bar_chart 📊
email 📧
envelope ✉
inbox_tray 📥
outbox_tray 📤
package 📦
mailbox 📫
bell 🔔
no_bell 🔕
loudspeaker 📢
mega 📣
mag 🔍
mag_right 🔎
lock 🔒
unlock 🔓
key 🔑
old_key 🗝
hammer 🔨
hammer_and_wrench 🛠
wrench 🔧
nut_and_bolt 🔩
gear ⚙
toolbox 🧰
magnet 🧲
test_tube 🧪
microscope 🔬
telescope 🔭
satellite 📡
battery 🔋
electric_plug 🔌
bulb 💡
flashlight 🔦
candle 🕯
computer 💻
desktop_computer 🖥
keyboard ⌨
iphone 📱
phone ☎
floppy_disk 💾
cd 💿
dvd 📀
camera 📷
movie_camera 🎥
tv 📺
moneybag 💰
dollar 💵
credit_card 💳
gem 💎
scales ⚖
crown 👑
tophat 🎩
mortar_board 🎓
house 🏠
office 🏢
hospital 🏥
factory 🏭
tent ⛺
bricks 🧱
warning ⚠
no_entry ⛔
no_entry_sign 🚫
x ❌
heavy_check_mark ✔
ballot_box_with_check ☑
heavy_multiplication_x ✖
heavy_plus_sign ➕
heavy_minus_sign ➖
question ❓
grey_question ❔
exclamation ❗
grey_exclamation ❕
bangbang ‼
interrobang ⁉
recycle ♻
infinity ♾
arrow_right ➡
arrow_left ⬅
arrow_up ⬆
arrow_down ⬇
arrows_counterclockwise 🔄
repeat 🔁
leftwards_arrow_with_hook ↩
arrow_forward ▶
pause_button ⏸
stop_button ⏹
fast_forward ⏩
rewind ⏪
new 🆕
free 🆓
up 🆙
cool 🆒
ok 🆗
sos 🆘
information_source ℹ
large_green_circle 🟢
large_yellow_circle 🟡
large_orange_circle 🟠
red_circle 🔴
large_blue_circle 🔵
large_purple_circle 🟣
black_circle ⚫
white_circle ⚪
large_green_square 🟩
large_yellow_square 🟨
large_red_square 🟥
white_square_button 🔳
black_square_button 🔲
small_blue_diamond 🔹
small_orange_diamond 🔸
radio_button 🔘
hash #️⃣
zero 0️⃣
one 1️⃣
two 2️⃣
three 3️⃣
four 4️⃣
five 5️⃣
six 6️⃣
seven 7️⃣
eight 8️⃣
nine 9️⃣
keycap_ten 🔟
pirate_flag 🏴‍☠
rainbow_flag 🏳‍🌈
white_flag 🏳
crystal_ball 🔮
magic_wand 🪄
pill 💊
syringe 💉
dna 🧬
thermometer 🌡
umbrella_with_rain_drops ☔
moyai 🗿
ninja 🥷
technologist 🧑‍💻
detective 🕵
mage 🧙
superhero 🦸
zombie 🧟
vampire 🧛
santa 🎅
snowman ☃
christmas_tree 🎄
jack_o_lantern 🎃
fireworks 🎆
sparkler 🎇
kite 🪁
soccer ⚽
basketball 🏀
football 🏈
baseball ⚾
tennis 🎾
bowling 🎳
golf ⛳
ski 🎿
bicyclist 🚴
weight_lifter 🏋
chess_pawn ♟
spades ♠
hearts ♥
diamonds ♦
clubs ♣
melting_face 🫠
saluting_face 🫡
face_holding_back_tears 🥹
heart_hands 🫶
`

var emojiAliases = map[string]string{
	"+1":         "thumbs_up",
	"thumbsup":   "thumbs_up",
	"-1":         "thumbs_down",
	"thumbsdown": "thumbs_down",
	"❤️":         "heart",
}

var emojiGlyphs, emojiNames = func() (map[string]string, map[string]string) {
	glyphs, names := map[string]string{}, map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(emojiTable), "\n") {
		name, glyph, _ := strings.Cut(line, " ")
		glyphs[name] = glyph
		if _, dup := names[glyph]; !dup {
			names[glyph] = name
		}
		if !strings.HasSuffix(glyph, "\u200d") && len([]rune(glyph)) == 1 {
			if _, dup := names[glyph+"\ufe0f"]; !dup {
				names[glyph+"\ufe0f"] = name
			}
		}
	}
	for alias, name := range emojiAliases {
		names[alias] = name
	}
	return glyphs, names
}()

func NormalizeEmoji(s string) (string, error) {
	s = strings.TrimSpace(s)
	if name, ok := emojiNames[s]; ok {
		return name, nil
	}
	name := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(s, ":"), ":"))
	name, _, _ = strings.Cut(name, "::")
	if alias, ok := emojiNames[name]; ok {
		return alias, nil
	}
	if !emojiRe.MatchString(name) {
		return "", fmt.Errorf("%w: emoji %q", ErrInvalid, s)
	}
	return name, nil
}

func EmojiGlyph(name string) string {
	if g, ok := emojiGlyphs[name]; ok {
		return g
	}
	if alias, ok := emojiAliases[name]; ok {
		return emojiGlyphs[alias]
	}
	return ":" + name + ":"
}

func ReplaceShortcodes(text string) string {
	return shortcodeRe.ReplaceAllStringFunc(text, func(code string) string {
		name := shortcodeRe.FindStringSubmatch(code)[1]
		if g := EmojiGlyph(name); g != ":"+name+":" {
			return g
		}
		return code
	})
}
