# OpenCV.js に入れる関数の一覧(表紙の四隅の検出 §9 に要るものだけ)。
# OpenCV の platforms/js/build_js.py の --config に渡す。embindgen.py がこのファイルを読み、
# makeWhiteList はそちらで定める。Mat・MatVector・Size・Point などの型は、一覧に書かなくても入る。
# 使う関数を増やしたら、ここに足して OpenCV.js を作り直す(.github/workflows/opencv-js.yml)。

core = {
    '': [],
}

imgproc = {
    '': [
        'approxPolyDP',
        'arcLength',
        'Canny',
        'contourArea',
        'convexHull',
        'cvtColor',
        'dilate',
        'findContours',
        'GaussianBlur',
        'threshold',
    ],
}

white_list = makeWhiteList([core, imgproc])
