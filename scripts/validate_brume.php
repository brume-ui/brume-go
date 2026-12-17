<?php

use Brume\Tests\Support\JsonSchema;

require 'vendor/autoload.php';
$cases = json_decode(stream_get_contents(STDIN), false, 512, JSON_THROW_ON_ERROR);
foreach ($cases as $case) {
    $errors = JsonSchema::errors($case->data, $case->def);
    if (($errors === []) !== $case->valid) {
        throw new RuntimeException($case->name.' '.implode(', ', $errors));
    }
}
